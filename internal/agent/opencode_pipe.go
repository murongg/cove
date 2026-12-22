package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// OpenCode 2.6's private ACP service owns the shell. Its shared HTTP
// service can remove the job without actually interrupting the command.
type openCodePTY struct {
	Protocol      int
	Socket, Token string
}

type openCodePipeResponse struct {
	Type, Signal string
	Processes    []struct {
		ID        int64
		Mode      string
		Lifecycle struct{ Status string }
		Pipe      struct {
			Metadata struct {
				ID       string
				ToolCall struct{ SessionID, CallID string }
			}
		}
	}
}

// Protocol 9 uses one length-prefixed JSON request per Unix connection.
func (d openCodePTY) request(ctx context.Context, request map[string]any) openCodePipeResponse {
	var empty, result openCodePipeResponse
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", d.Socket)
	if err != nil {
		return empty
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return empty
	}
	payload, err := json.Marshal(map[string]any{"token": d.Token, "request": request})
	if err != nil || binary.Write(conn, binary.BigEndian, uint32(len(payload))) != nil {
		return empty
	}
	if _, err := conn.Write(payload); err != nil {
		return empty
	}
	var size uint32
	if binary.Read(conn, binary.BigEndian, &size) != nil || size > 8<<20 {
		return empty
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(conn, data); err != nil || json.Unmarshal(data, &result) != nil {
		return empty
	}
	return result
}

// Revalidate ownership at click time. The daemon's opaque pipe ID is scoped
// to this registration; never signal an OS PID from a tool result.
func (m *openCodeTasks) shellPipe(ctx context.Context, sid string, task BackgroundTask, stop bool) bool {
	if sid == "" || m.ptyRoot == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dirs, err := os.ReadDir(m.ptyRoot)
	if err != nil {
		return false
	}
	for _, dir := range dirs {
		if !dir.IsDir() || ctx.Err() != nil {
			continue
		}
		path := filepath.Join(m.ptyRoot, dir.Name(), "service.json")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 {
			continue
		}
		data, err := os.ReadFile(path)
		var d openCodePTY
		if err != nil || json.Unmarshal(data, &d) != nil || d.Protocol != 9 || d.Token == "" || !filepath.IsAbs(d.Socket) {
			continue
		}
		list := d.request(ctx, map[string]any{"op": "list", "mode": "pipe"})
		if list.Type != "processes" {
			continue
		}
		for _, p := range list.Processes {
			meta := p.Pipe.Metadata
			if p.ID <= 0 || p.Mode != "pipe" || p.Lifecycle.Status != "running" || meta.ID != task.ID || meta.ToolCall.SessionID != sid || (task.ToolID != "" && meta.ToolCall.CallID != task.ToolID) {
				continue
			}
			if !stop {
				return true
			}
			if d.request(ctx, map[string]any{"op": "signal", "id": p.ID, "signal": "SIGKILL"}).Type != "ok" {
				return false
			}
			exit := d.request(ctx, map[string]any{"op": "wait", "id": p.ID})
			return exit.Type == "exited" && exit.Signal == "SIGKILL"
		}
	}
	return false
}
