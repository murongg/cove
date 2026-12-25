package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"cove/internal/config"
	"cove/internal/core"
)

// ScopeError indicates the host rejected a request because the paired device
// does not hold the required authorization scope (e.g. "terminal" or "admin").
type ScopeError struct {
	RequiredScope string
	Message       string
}

func (e *ScopeError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "missing required scope: " + e.RequiredScope
}

// ControlConflictError indicates another client currently owns soft control
// over the target thread.
type ControlConflictError struct {
	Controller ThreadController
	Message    string
}

func (e *ControlConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("thread controlled by %s", e.Controller.DeviceName)
}

// AuthMeResponse is returned by GET /api/v1/auth/me.
type AuthMeResponse struct {
	Device PublicDevice  `json:"device"`
	Host   core.HostInfo `json:"host"`
}

// WorktreeIgnoredConflictError is returned on HTTP 409 when removing a worktree
// with ignored files that need explicit user confirmation.
type WorktreeIgnoredConflictError struct {
	Message string
	Count   int
}

func (e *WorktreeIgnoredConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "worktree contains ignored files"
}

type requestOptions struct {
	method      string
	headers     map[string]string
	timeout     time.Duration
	rawBody     io.Reader
	contentType string
}

func (h Host) doRequest(ctx context.Context, path string, input, output any, opts requestOptions) error {
	method := opts.method
	if method == "" {
		if input != nil || opts.rawBody != nil {
			method = http.MethodPost
		} else {
			method = http.MethodGet
		}
	}
	timeout := opts.timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
		if method != http.MethodGet && path != "/pair" {
			timeout = 2 * time.Minute
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body io.Reader = opts.rawBody
	contentType := opts.contentType
	if body == nil && input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		contentType = "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, h.URL+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if h.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.Token)
	}
	for k, v := range opts.headers {
		req.Header.Set(k, v)
	}
	res, err := workspaceHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 {
		if output == nil {
			_, err = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			return err
		}
		return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(output)
	}
	if res.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
	if res.StatusCode == http.StatusForbidden {
		var payload struct {
			Error         string `json:"error"`
			RequiredScope string `json:"required_scope"`
		}
		if json.Unmarshal(raw, &payload) == nil && payload.RequiredScope != "" {
			return &ScopeError{RequiredScope: payload.RequiredScope, Message: payload.Error}
		}
	}
	if res.StatusCode == http.StatusConflict {
		var payload struct {
			Error      string           `json:"error"`
			Code       string           `json:"code"`
			Controller ThreadController `json:"controller"`
			Ignored    int              `json:"ignored_files"`
		}
		if json.Unmarshal(raw, &payload) == nil {
			if payload.Code == "control_conflict" {
				return &ControlConflictError{Controller: payload.Controller, Message: payload.Error}
			}
			if payload.Ignored > 0 {
				return &WorktreeIgnoredConflictError{Message: payload.Error, Count: payload.Ignored}
			}
		}
	}
	var failure struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &failure) == nil && failure.Error != "" {
		return errors.New(failure.Error)
	}
	return errors.New(res.Status)
}

func softControlHeaders(force bool) map[string]string {
	h := map[string]string{"X-Cove-Control-Mode": "soft"}
	if force {
		h["X-Cove-Force-Control"] = "1"
	}
	return h
}

// AuthMe fetches this client's device identity and current granted scopes.
func (h Host) AuthMe(ctx context.Context) (AuthMeResponse, error) {
	var res AuthMeResponse
	err := h.doRequest(ctx, "/auth/me", nil, &res, requestOptions{method: http.MethodGet})
	return res, err
}

// ListDevices fetches the host's paired devices and scopes.
func (h Host) ListDevices(ctx context.Context) ([]PublicDevice, error) {
	var res struct {
		Devices []PublicDevice `json:"devices"`
	}
	err := h.doRequest(ctx, "/devices", nil, &res, requestOptions{method: http.MethodGet})
	return res.Devices, err
}

// UpdateDeviceScopes modifies a paired device's granted scopes (requires admin scope).
func (h Host) UpdateDeviceScopes(ctx context.Context, deviceID string, scopes []string) (PublicDevice, error) {
	var res PublicDevice
	err := h.doRequest(ctx, "/devices/"+url.PathEscape(deviceID)+"/scopes", map[string]any{"scopes": scopes}, &res, requestOptions{method: http.MethodPatch})
	return res, err
}

// RevokeDevice revokes a paired device token on the host.
func (h Host) RevokeDevice(ctx context.Context, deviceID string) error {
	return h.doRequest(ctx, "/devices/"+url.PathEscape(deviceID), nil, nil, requestOptions{method: http.MethodDelete})
}

// Controls returns active soft control leases for threads on the host.
func (h Host) Controls(ctx context.Context) (map[string]ThreadController, error) {
	var res struct {
		Controllers map[string]ThreadController `json:"controllers"`
	}
	err := h.doRequest(ctx, "/control", nil, &res, requestOptions{method: http.MethodGet})
	return res.Controllers, err
}

// TakeThreadControl claims soft write control for threadID.
func (h Host) TakeThreadControl(ctx context.Context, threadID string) (ThreadController, error) {
	var res ThreadController
	err := h.doRequest(ctx, threadPath(threadID)+"/control", struct{}{}, &res, requestOptions{method: http.MethodPost})
	return res, err
}

// ReleaseThreadControl releases this client's soft write control on threadID.
func (h Host) ReleaseThreadControl(ctx context.Context, threadID string) error {
	return h.doRequest(ctx, threadPath(threadID)+"/control", nil, nil, requestOptions{method: http.MethodDelete})
}

// SendSoft sends a message using soft multi-client control checking.
func (h Host) SendSoft(ctx context.Context, id string, in core.SendMessageInput, force bool) error {
	return h.doRequest(ctx, threadPath(id)+"/messages", in, nil, requestOptions{
		method:  http.MethodPost,
		headers: softControlHeaders(force),
	})
}

// SendAttachments uploads multipart file attachments along with a prompt.
func (h Host) SendAttachments(ctx context.Context, id string, in core.SendMessageInput, files []struct {
	Name string
	Data []byte
}, force bool) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	metaJSON, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if err := mw.WriteField("metadata", string(metaJSON)); err != nil {
		return err
	}
	for _, f := range files {
		pw, err := mw.CreateFormFile("file", f.Name)
		if err != nil {
			return err
		}
		if _, err := pw.Write(f.Data); err != nil {
			return err
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}
	return h.doRequest(ctx, threadPath(id)+"/messages/attachments", nil, nil, requestOptions{
		method:      http.MethodPost,
		rawBody:     bytes.NewReader(buf.Bytes()),
		contentType: mw.FormDataContentType(),
		headers:     softControlHeaders(force),
		timeout:     2 * time.Minute,
	})
}

// FetchImage downloads a message image (or resized thumbnail when width > 0).
func (h Host) FetchImage(ctx context.Context, threadID, messageID, imageID string, width int) ([]byte, string, error) {
	p := threadPath(threadID) + "/messages/" + url.PathEscape(messageID) + "/images/" + url.PathEscape(imageID)
	if width > 0 {
		p += "?w=" + strconv.Itoa(width)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.URL+"/api/v1"+p, nil)
	if err != nil {
		return nil, "", err
	}
	if h.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.Token)
	}
	res, err := workspaceHTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, "", ErrUnauthorized
	}
	if res.StatusCode/100 != 2 {
		return nil, "", errors.New(res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 20<<20))
	return data, res.Header.Get("Content-Type"), err
}

// ListDirectory browses directories on the host for repository selection.
func (h Host) ListDirectory(ctx context.Context, dir string) (core.DirListing, error) {
	p := "/fs/list"
	if strings.TrimSpace(dir) != "" {
		p += "?path=" + url.QueryEscape(dir)
	}
	var res core.DirListing
	err := h.doRequest(ctx, p, nil, &res, requestOptions{method: http.MethodGet})
	return res, err
}

// RemoveRepo removes a registered repository from the host workspace.
func (h Host) RemoveRepo(ctx context.Context, repoID string) error {
	return h.doRequest(ctx, "/repos/"+url.PathEscape(repoID), nil, nil, requestOptions{method: http.MethodDelete})
}

// ListWorktrees lists existing linked Git worktrees for repoID on the host.
func (h Host) ListWorktrees(ctx context.Context, repoID string) ([]core.WorktreeEntry, error) {
	var res struct {
		Worktrees []core.WorktreeEntry `json:"worktrees"`
	}
	err := h.doRequest(ctx, "/repos/"+url.PathEscape(repoID)+"/worktrees", nil, &res, requestOptions{method: http.MethodGet})
	return res.Worktrees, err
}

// UpdateThread patches a thread's model, effort, permission mode, pin state, title, or unread flag.
func (h Host) UpdateThread(ctx context.Context, id string, in core.UpdateThreadInput) (core.Thread, error) {
	var th core.Thread
	err := h.doRequest(ctx, threadPath(id), in, &th, requestOptions{method: http.MethodPatch})
	return th, err
}

// SetUnread updates a thread's unread flag on the host.
func (h Host) SetUnread(ctx context.Context, id string, unread bool) error {
	return h.doRequest(ctx, threadPath(id)+"/unread", map[string]bool{"unread": unread}, nil, requestOptions{method: http.MethodPut})
}

// InspectWorktreeRemoval inspects dirty/unmerged state before deleting a thread's worktree.
func (h Host) InspectWorktreeRemoval(ctx context.Context, id string) (core.WorktreeRemovalInfo, error) {
	var res core.WorktreeRemovalInfo
	err := h.doRequest(ctx, threadPath(id)+"/worktree/inspect", nil, &res, requestOptions{method: http.MethodGet})
	return res, err
}

// DeleteThread deletes a thread (and optionally its linked Git worktree) on the host.
func (h Host) DeleteThread(ctx context.Context, id string, removeWorktree, discardIgnored bool) error {
	q := url.Values{}
	if removeWorktree {
		q.Set("remove_worktree", "1")
	}
	if discardIgnored {
		q.Set("discard_ignored", "1")
	}
	p := threadPath(id)
	if enc := q.Encode(); enc != "" {
		p += "?" + enc
	}
	return h.doRequest(ctx, p, nil, nil, requestOptions{method: http.MethodDelete})
}

// ListThreadFiles lists files and subdirectories under relDir inside threadID's workspace.
func (h Host) ListThreadFiles(ctx context.Context, id, relDir string) ([]core.FileEntry, error) {
	p := threadPath(id) + "/files"
	if strings.TrimSpace(relDir) != "" {
		p += "?path=" + url.QueryEscape(relDir)
	}
	var res struct {
		Entries []core.FileEntry `json:"entries"`
	}
	err := h.doRequest(ctx, p, nil, &res, requestOptions{method: http.MethodGet})
	return res.Entries, err
}

// ReadThreadFile reads a text file inside threadID's workspace.
func (h Host) ReadThreadFile(ctx context.Context, id, relPath string) (core.FileContent, error) {
	p := threadPath(id) + "/file?path=" + url.QueryEscape(relPath)
	var res core.FileContent
	err := h.doRequest(ctx, p, nil, &res, requestOptions{method: http.MethodGet})
	return res, err
}

// WriteThreadFile saves a text file inside threadID's workspace.
func (h Host) WriteThreadFile(ctx context.Context, id, relPath, content string, force bool) error {
	return h.doRequest(ctx, threadPath(id)+"/file", map[string]string{
		"path":    relPath,
		"content": content,
	}, nil, requestOptions{
		method:  http.MethodPut,
		headers: softControlHeaders(force),
	})
}

// UpsertReviewNote saves an inline diff review note on threadID.
func (h Host) UpsertReviewNote(ctx context.Context, id string, note config.SavedReviewNote) ([]config.SavedReviewNote, error) {
	var res struct {
		Notes []config.SavedReviewNote `json:"notes"`
	}
	err := h.doRequest(ctx, threadPath(id)+"/review-notes", note, &res, requestOptions{method: http.MethodPost})
	return res.Notes, err
}

// DeleteReviewNote removes an inline diff review note from threadID.
func (h Host) DeleteReviewNote(ctx context.Context, id, noteID string) ([]config.SavedReviewNote, error) {
	var res struct {
		Notes []config.SavedReviewNote `json:"notes"`
	}
	err := h.doRequest(ctx, threadPath(id)+"/review-notes/"+url.PathEscape(noteID), nil, &res, requestOptions{method: http.MethodDelete})
	return res.Notes, err
}

// ThreadPR fetches PR details, CI checks, and comments for threadID.
func (h Host) ThreadPR(ctx context.Context, id string, refresh bool) (core.PRDetails, error) {
	var res core.PRDetails
	if refresh {
		err := h.doRequest(ctx, threadPath(id)+"/pr/refresh", struct{}{}, &res, requestOptions{method: http.MethodPost})
		return res, err
	}
	err := h.doRequest(ctx, threadPath(id)+"/pr", nil, &res, requestOptions{method: http.MethodGet})
	return res, err
}

// PRRunLogs fetches failed CI workflow logs for runID.
func (h Host) PRRunLogs(ctx context.Context, id, runID string) (string, error) {
	var res struct {
		Logs string `json:"logs"`
	}
	err := h.doRequest(ctx, threadPath(id)+"/pr/runs/"+url.PathEscape(runID)+"/logs", nil, &res, requestOptions{method: http.MethodGet})
	return res.Logs, err
}

// PRRunRerun triggers a rerun of failed CI workflow runID.
func (h Host) PRRunRerun(ctx context.Context, id, runID string) error {
	return h.doRequest(ctx, threadPath(id)+"/pr/runs/"+url.PathEscape(runID)+"/rerun", struct{}{}, nil, requestOptions{method: http.MethodPost})
}

// HostSettings fetches host-level workspace and agent settings.
func (h Host) HostSettings(ctx context.Context) (core.HostSettings, error) {
	var res core.HostSettings
	err := h.doRequest(ctx, "/host/settings", nil, &res, requestOptions{method: http.MethodGet})
	return res, err
}

// UpdateHostSettings patches host-level workspace and agent settings (requires admin scope).
func (h Host) UpdateHostSettings(ctx context.Context, in core.HostSettingsUpdate) (core.HostSettings, error) {
	var res core.HostSettings
	err := h.doRequest(ctx, "/host/settings", in, &res, requestOptions{method: http.MethodPatch})
	return res, err
}

// HostAgents lists CLI agents installed/available on the host.
func (h Host) HostAgents(ctx context.Context) ([]core.HostAgentStatus, error) {
	var res struct {
		Agents []core.HostAgentStatus `json:"agents"`
	}
	err := h.doRequest(ctx, "/host/agents", nil, &res, requestOptions{method: http.MethodGet})
	return res.Agents, err
}

// HostAgentAction installs or updates a CLI agent on the host (requires admin scope).
func (h Host) HostAgentAction(ctx context.Context, providerID, action string) (string, error) {
	var res struct {
		OK   bool   `json:"ok"`
		Logs string `json:"logs"`
	}
	err := h.doRequest(ctx, "/host/agents/"+url.PathEscape(providerID)+"/action", map[string]string{"action": action}, &res, requestOptions{
		method:  http.MethodPost,
		timeout: 5 * time.Minute,
	})
	return res.Logs, err
}

// HostQuota queries account usage/quota on the host.
func (h Host) HostQuota(ctx context.Context) ([]core.HostQuotaEntry, error) {
	var res struct {
		Quotas []core.HostQuotaEntry `json:"quotas"`
	}
	// Host probes run concurrently with a 32s per-agent budget (e.g. Grok/Antigravity/Hermes).
	err := h.doRequest(ctx, "/host/quota", nil, &res, requestOptions{
		method:  http.MethodGet,
		timeout: 35 * time.Second,
	})
	return res.Quotas, err
}

// ListTerminals lists active host PTY sessions (optionally filtered by threadID).
func (h Host) ListTerminals(ctx context.Context, threadID string) ([]TerminalInfo, error) {
	p := "/terminals"
	if threadID != "" {
		p += "?thread_id=" + url.QueryEscape(threadID)
	}
	var res struct {
		Terminals []TerminalInfo `json:"terminals"`
	}
	err := h.doRequest(ctx, p, nil, &res, requestOptions{method: http.MethodGet})
	return res.Terminals, err
}

// CreateTerminal creates or reuses a host PTY session (requires terminal scope).
func (h Host) CreateTerminal(ctx context.Context, in TerminalCreateInput) (TerminalInfo, error) {
	var res TerminalInfo
	err := h.doRequest(ctx, "/terminals", in, &res, requestOptions{method: http.MethodPost})
	return res, err
}

// CloseTerminal terminates a host PTY session.
func (h Host) CloseTerminal(ctx context.Context, id string) error {
	return h.doRequest(ctx, "/terminals/"+url.PathEscape(id), nil, nil, requestOptions{method: http.MethodDelete})
}

// TakeTerminalControl claims keyboard & resize control over terminal id.
func (h Host) TakeTerminalControl(ctx context.Context, id string) (TerminalInfo, error) {
	var res TerminalInfo
	err := h.doRequest(ctx, "/terminals/"+url.PathEscape(id)+"/control", struct{}{}, &res, requestOptions{method: http.MethodPost})
	return res, err
}
