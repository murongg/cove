package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cove/internal/core"
)

// Host is a paired workspace endpoint. Keep its credentials out of workspace
// snapshots, synced preferences and logs.
type Host struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Token    string `json:"token"`
	ClientID string `json:"client_id"`
}

func LoadHosts(path string) ([]Host, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) || path == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var hosts []Host
	if err = json.Unmarshal(data, &hosts); err != nil {
		return nil, err
	}
	return hosts, nil
}

func SaveHosts(path string, hosts []Host) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".hosts-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(hosts)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func PairHost(ctx context.Context, raw, code, name string, known ...Host) (Host, error) {
	base, err := NormalizeCustomEndpointURL(raw)
	if err != nil {
		return Host{}, err
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return Host{}, errors.New("invalid host address")
	}
	h := Host{URL: base, ClientID: "desktop-" + randomTokenHex(16)}
	for _, saved := range known {
		if saved.URL == base && saved.ClientID != "" {
			h.ClientID = saved.ClientID
		}
	}
	var reply struct {
		Token string
		Host  core.HostInfo
	}
	err = h.request(ctx, "/pair", map[string]string{"code": strings.TrimSpace(code), "device_name": name, "client_id": h.ClientID}, &reply)
	if err != nil {
		return Host{}, err
	}
	if reply.Token == "" {
		return Host{}, errors.New("missing device token")
	}
	h.Token = reply.Token
	h.Name = reply.Host.Name
	if h.Name == "" {
		h.Name = u.Host
	}
	return h, nil
}

// A redirect must never forward credentials, prompts or pairing codes.
var workspaceHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (h Host) open(ctx context.Context, path string, input any) (io.ReadCloser, error) {
	var body io.Reader
	method := http.MethodGet
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, h.URL+"/api/v1"+path, body)
	if err != nil {
		return nil, err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.Token)
	}
	res, err := workspaceHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode/100 == 2 {
		return res.Body, nil
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return nil, ErrUnauthorized
	}
	var failure struct{ Error string }
	if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&failure) == nil && failure.Error != "" {
		return nil, errors.New(failure.Error)
	}
	return nil, errors.New(res.Status)
}

func (h Host) request(ctx context.Context, path string, input, output any) error {
	timeout := 20 * time.Second
	if input != nil && path != "/pair" {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := h.open(ctx, path, input)
	if err != nil {
		return err
	}
	defer body.Close()
	if output == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(body, 4096))
		return err
	}
	return json.NewDecoder(io.LimitReader(body, 64<<20)).Decode(output)
}

func (h Host) Snapshot(ctx context.Context) (s core.Snapshot, err error) {
	err = h.request(ctx, "/snapshot", nil, &s)
	return
}

func threadPath(id string) string { return "/threads/" + url.PathEscape(id) }

func (h Host) Thread(ctx context.Context, id string) (th core.Thread, err error) {
	err = h.request(ctx, threadPath(id), nil, &th)
	return
}

func (h Host) RegisterRepo(ctx context.Context, path string) (repo core.Repo, err error) {
	err = h.request(ctx, "/repos", map[string]string{"path": path}, &repo)
	return
}

func (h Host) CreateThread(ctx context.Context, in core.CreateThreadInput) (th core.Thread, err error) {
	err = h.request(ctx, "/threads", in, &th)
	return
}

func (h Host) Send(ctx context.Context, id string, in core.SendMessageInput) error {
	return h.request(ctx, threadPath(id)+"/messages", in, nil)
}

func (h Host) Cancel(ctx context.Context, id string) error {
	return h.request(ctx, threadPath(id)+"/cancel", struct{}{}, nil)
}

func (h Host) Queue(ctx context.Context, id, message, action string) error {
	return h.request(ctx, threadPath(id)+"/queue/"+url.PathEscape(message)+"/"+url.PathEscape(action), struct{}{}, nil)
}

func (h Host) Answer(ctx context.Context, id, question string, in core.AnswerQuestionInput) error {
	return h.request(ctx, threadPath(id)+"/questions/"+url.PathEscape(question), in, nil)
}

func (h Host) Decide(ctx context.Context, id, decision string) error {
	return h.request(ctx, "/approvals/"+url.PathEscape(id), map[string]string{"decision": decision}, nil)
}

func (h Host) Diffs(ctx context.Context, id string) ([]core.DiffFile, error) {
	var result struct{ Files []core.DiffFile }
	err := h.request(ctx, threadPath(id)+"/diff", nil, &result)
	return result.Files, err
}

// DownloadMessageFile streams a host message file into dst with a bounded size limit.
func (h Host) DownloadMessageFile(ctx context.Context, threadID, messageID, fileID string, dst io.Writer) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	path := threadPath(threadID) + "/messages/" + url.PathEscape(messageID) + "/files/" + url.PathEscape(fileID) + "?download=1"
	body, err := h.open(ctx, path, nil)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	n, err := io.Copy(dst, io.LimitReader(body, maxMessageFileBytes+1))
	if err != nil {
		return n, err
	}
	if n > maxMessageFileBytes {
		return n, fmt.Errorf("file exceeds %d MiB limit", maxMessageFileBytes>>20)
	}
	return n, nil
}

func (h Host) CommitAndPush(ctx context.Context, id, message string) error {
	return h.request(ctx, threadPath(id)+"/git/commit", map[string]string{"message": message}, nil)
}

func (h Host) CreatePR(ctx context.Context, id, title, body string) (pr core.PRResult, err error) {
	err = h.request(ctx, threadPath(id)+"/git/pr", map[string]string{"title": title, "body": body}, &pr)
	return
}

// Watch treats events as invalidations. A fresh snapshot after a disconnect
// also handles host restarts, where the sequence counter starts over.
func (h Host) Watch(ctx context.Context, since uint64, notify func(string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The server sends a heartbeat every 15 seconds, even on an idle workspace.
	timer := time.AfterFunc(45*time.Second, cancel)
	defer timer.Stop()
	body, err := h.open(ctx, "/events?since="+strconv.FormatUint(since, 10), nil)
	if err != nil {
		return err
	}
	defer body.Close()
	// Sequence zero subscribes only to future events. Close the gap between
	// the initial snapshot and the server registering this subscription.
	if since == 0 {
		notify("resync_required")
	}
	scan := bufio.NewScanner(body)
	scan.Buffer(nil, 16<<20)
	var kind string
	for scan.Scan() {
		timer.Reset(45 * time.Second)
		line := scan.Bytes()
		if bytes.HasPrefix(line, []byte("event:")) {
			kind = strings.TrimSpace(string(line[6:]))
		}
		if len(line) == 0 && kind != "" {
			notify(kind)
			kind = ""
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	return fmt.Errorf("SSE: %w", io.EOF)
}
