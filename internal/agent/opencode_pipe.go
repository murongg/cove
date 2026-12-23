package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenCode 2.6's private ACP service owns the shell. Its shared HTTP
// service can remove the job without actually interrupting the command.
type openCodePTY struct {
	Protocol      int
	Socket, Token string
}

type openCodePipeResponse struct {
	Type      string
	Processes []openCodePipeProcess
}

type openCodePipeProcess struct {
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

const openCodePipeTimeout = 2 * time.Second

// The daemon's opaque pipe ID is scoped to this registration; never use an
// OS PID from a tool result to identify or signal a command.
func (m *openCodeTasks) shellPipe(ctx context.Context, sid string, task BackgroundTask) (openCodePTY, openCodePipeProcess) {
	if sid == "" || m.ptyRoot == "" {
		return openCodePTY{}, openCodePipeProcess{}
	}
	dirs, err := os.ReadDir(m.ptyRoot)
	if err != nil {
		return openCodePTY{}, openCodePipeProcess{}
	}
	var exitedDaemon openCodePTY
	var exited openCodePipeProcess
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
			if p.ID <= 0 || p.Mode != "pipe" || meta.ID != task.ID || meta.ToolCall.SessionID != sid || (task.ToolID != "" && meta.ToolCall.CallID != task.ToolID) {
				continue
			}
			switch p.Lifecycle.Status {
			case "running":
				return d, p
			case "exited":
				exitedDaemon, exited = d, p
			}
		}
	}
	return exitedDaemon, exited
}

func (m *openCodeTasks) stopShell(ctx context.Context, sid string, task BackgroundTask) bool {
	attempt, cancel := context.WithTimeout(ctx, openCodePipeTimeout)
	defer cancel()
	d, p := m.shellPipe(attempt, sid, task)
	switch p.Lifecycle.Status {
	case "exited":
		return true
	case "running":
		if d.request(attempt, map[string]any{"op": "signal", "id": p.ID, "signal": "SIGKILL"}).Type == "ok" &&
			d.request(attempt, map[string]any{"op": "wait", "id": p.ID}).Type == "exited" {
			return true
		}
	default:
		return false
	}

	// A lost response can follow a successful signal. Recheck ownership and
	// exit state with a fresh deadline before reporting a failure.
	check, cancelCheck := context.WithTimeout(ctx, openCodePipeTimeout)
	defer cancelCheck()
	_, p = m.shellPipe(check, sid, task)
	return p.Lifecycle.Status == "exited"
}

// A pipe exit disables the stop action. The monitor keeps the task until
// OpenCode handles the completion notification and reaches idle.
func (m *openCodeTasks) updateShellTasks(ctx context.Context, sid string, tasks []BackgroundTask) {
	if m.ptyRoot == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, openCodePipeTimeout)
	defer cancel()
	for i, task := range tasks {
		if !strings.HasPrefix(task.ID, "sh_") {
			continue
		}
		previous := m.current.lookup(task.ID)
		tasks[i].ShellStop, tasks[i].ShellExited = previous.ShellStop, previous.ShellExited
		if previous.ShellExited {
			continue
		}
		_, p := m.shellPipe(ctx, sid, task)
		if p.ID > 0 {
			tasks[i].ShellStop, tasks[i].ShellExited = true, p.Lifecycle.Status == "exited"
		}
	}
}
