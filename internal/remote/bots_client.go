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
	"strings"
	"time"

	"cove/internal/bots"
	"cove/internal/core"
	"cove/internal/git"
)

// ErrBotsUnsupported is returned when a paired remote host runs an older
// cove-serve version without /api/v1/bots/* endpoints (404 / 501).
var ErrBotsUnsupported = errors.New("remote host does not support Bots API")

func (h Host) doMethod(ctx context.Context, method, path string, input, output any) error {
	timeout := 20 * time.Second
	if method != http.MethodGet {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.URL+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.Token)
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
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusNotImplemented {
		return ErrBotsUnsupported
	}
	var failure struct{ Error string }
	if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&failure) == nil && failure.Error != "" {
		return errors.New(failure.Error)
	}
	return errors.New(res.Status)
}

func botPath(id string) string { return "/bots/" + url.PathEscape(id) }

func (h Host) BotsSnapshot(ctx context.Context) (snap BotsSnapshot, err error) {
	err = h.doMethod(ctx, http.MethodGet, "/bots/snapshot", nil, &snap)
	return
}

// WatchBots subscribes to GET /api/v1/bots/events SSE notifications on the remote host.
func (h Host) WatchBots(ctx context.Context, notify func(string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(45*time.Second, cancel)
	defer timer.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.URL+"/api/v1/bots/events", nil)
	if err != nil {
		return err
	}
	if h.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.Token)
	}
	res, err := workspaceHTTP.Do(req)
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		defer res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			return ErrUnauthorized
		}
		if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusNotImplemented {
			return ErrBotsUnsupported
		}
		var failure struct{ Error string }
		if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&failure) == nil && failure.Error != "" {
			return errors.New(failure.Error)
		}
		return errors.New(res.Status)
	}
	body := res.Body
	defer body.Close()

	scan := bufio.NewScanner(body)
	scan.Buffer(nil, 4<<20)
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
	return fmt.Errorf("bots SSE: %w", io.EOF)
}

func (h Host) CreateBot(ctx context.Context, in bots.CreateBotInput) (*bots.Bot, error) {
	var out wireBot
	err := h.doMethod(ctx, http.MethodPost, "/bots", in, &out)
	if err != nil {
		return nil, err
	}
	return out.toBot(), nil
}

func (h Host) DeleteBot(ctx context.Context, botID string) error {
	return h.doMethod(ctx, http.MethodDelete, botPath(botID), nil, nil)
}

func (h Host) ToggleBotPause(ctx context.Context, botID string) (bool, error) {
	var out struct {
		Paused bool `json:"paused"`
	}
	err := h.doMethod(ctx, http.MethodPost, botPath(botID)+"/pause", struct{}{}, &out)
	return out.Paused, err
}

func (h Host) PatchBot(ctx context.Context, botID string, in BotPatchInput) (*bots.Bot, error) {
	var out wireBot
	err := h.doMethod(ctx, http.MethodPatch, botPath(botID), in, &out)
	if err != nil {
		return nil, err
	}
	return out.toBot(), nil
}

func (h Host) CreateBotChat(ctx context.Context, botID, title string) (ch bots.BotChat, err error) {
	err = h.doMethod(ctx, http.MethodPost, botPath(botID)+"/chats", map[string]string{"title": title}, &ch)
	return
}

func (h Host) DeleteBotChat(ctx context.Context, botID, chatID string) error {
	return h.doMethod(ctx, http.MethodDelete, botPath(botID)+"/chats/"+url.PathEscape(chatID), nil, nil)
}

func (h Host) ResetBotChat(ctx context.Context, botID, chatID string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/chats/"+url.PathEscape(chatID)+"/reset", struct{}{}, nil)
}

func (h Host) SendBotChatMessage(ctx context.Context, botID, chatID, text string) error {
	return h.SendBotChatMessageWithAttachments(ctx, botID, chatID, text, false, nil)
}

func (h Host) SendBotChatMessageWithAttachments(ctx context.Context, botID, chatID, text string, steer bool, attachments []core.AttachmentUpload) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/chats/"+url.PathEscape(chatID)+"/messages", BotMessageInput{
		Text:        text,
		Steer:       steer,
		Attachments: attachments,
	}, nil)
}

func (h Host) SteerBotChatMessage(ctx context.Context, botID, chatID, text string) error {
	return h.SendBotChatMessageWithAttachments(ctx, botID, chatID, text, true, nil)
}

func (h Host) CancelBotChat(ctx context.Context, botID, chatID string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/chats/"+url.PathEscape(chatID)+"/cancel", struct{}{}, nil)
}

func (h Host) DispatchBotWorker(ctx context.Context, botID string, in BotWorkerInput) (wk bots.BotWorker, err error) {
	err = h.doMethod(ctx, http.MethodPost, botPath(botID)+"/workers", in, &wk)
	return
}

func (h Host) BotWorkerDiff(ctx context.Context, botID, workerID string) ([]git.FileChange, error) {
	var out struct {
		Files []git.FileChange `json:"files"`
	}
	err := h.doMethod(ctx, http.MethodGet, botPath(botID)+"/workers/"+url.PathEscape(workerID)+"/diff", nil, &out)
	return out.Files, err
}

func (h Host) SendBotWorkerMessage(ctx context.Context, botID, workerID, text string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/workers/"+url.PathEscape(workerID)+"/messages", BotMessageInput{Text: text}, nil)
}

func (h Host) SteerBotWorkerMessage(ctx context.Context, botID, workerID, text string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/workers/"+url.PathEscape(workerID)+"/messages", BotMessageInput{Text: text, Steer: true}, nil)
}

func (h Host) CancelBotWorker(ctx context.Context, botID, workerID string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/workers/"+url.PathEscape(workerID)+"/cancel", struct{}{}, nil)
}

func (h Host) ResolveBotItem(ctx context.Context, botID, itemID, decision string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/items/"+url.PathEscape(itemID)+"/resolve", map[string]string{"decision": decision}, nil)
}

func (h Host) ChangeBotGoal(ctx context.Context, botID string, change bots.GoalChange) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/goals", change, nil)
}

func (h Host) AddBotAutomation(ctx context.Context, botID string, au bots.Automation) (out bots.Automation, err error) {
	err = h.doMethod(ctx, http.MethodPost, botPath(botID)+"/automations", au, &out)
	return
}

func (h Host) UpdateBotAutomation(ctx context.Context, botID, autoID string, au bots.Automation) (out bots.Automation, err error) {
	// Marshal explicit boolean/string fields without omitempty so clearing
	// SilentWhenOK, Once, Precheck, or CronExpr is transmitted over PATCH.
	payload := struct {
		Title        string `json:"title"`
		Prompt       string `json:"prompt"`
		Precheck     string `json:"precheck"`
		SilentWhenOK bool   `json:"silent_when_ok"`
		Trigger      string `json:"trigger"`
		Once         bool   `json:"once"`
		Cron         string `json:"cron"`
		EventSource  string `json:"event_source"`
		EventFilter  string `json:"event_filter"`
		Schedule     string `json:"schedule"`
	}{
		Title:        au.Title,
		Prompt:       au.Prompt,
		Precheck:     au.Precheck,
		SilentWhenOK: au.SilentWhenOK,
		Trigger:      au.Trigger,
		Once:         au.Once,
		Cron:         au.CronExpr,
		EventSource:  au.EventSource,
		EventFilter:  au.EventFilter,
		Schedule:     au.Schedule,
	}
	err = h.doMethod(ctx, http.MethodPatch, botPath(botID)+"/automations/"+url.PathEscape(autoID), payload, &out)
	return
}

func (h Host) DeleteBotAutomation(ctx context.Context, botID, autoID string) error {
	return h.doMethod(ctx, http.MethodDelete, botPath(botID)+"/automations/"+url.PathEscape(autoID), nil, nil)
}

func (h Host) ToggleBotAutomation(ctx context.Context, botID, autoID string) (bool, error) {
	var out struct {
		Enabled bool `json:"enabled"`
	}
	err := h.doMethod(ctx, http.MethodPost, botPath(botID)+"/automations/"+url.PathEscape(autoID)+"/toggle", struct{}{}, &out)
	return out.Enabled, err
}

func (h Host) RunBotAutomation(ctx context.Context, botID, autoID string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/automations/"+url.PathEscape(autoID)+"/run", struct{}{}, nil)
}

func (h Host) AddBotMemory(ctx context.Context, botID, fact string) (out bots.MemoryEntry, err error) {
	err = h.doMethod(ctx, http.MethodPost, botPath(botID)+"/memory", map[string]string{"fact": fact}, &out)
	return
}

func (h Host) UpdateBotMemory(ctx context.Context, botID, memID, fact string) error {
	return h.doMethod(ctx, http.MethodPatch, botPath(botID)+"/memory/"+url.PathEscape(memID), map[string]string{"fact": fact}, nil)
}

func (h Host) ForgetBotMemory(ctx context.Context, botID, memID string) error {
	return h.doMethod(ctx, http.MethodDelete, botPath(botID)+"/memory/"+url.PathEscape(memID), nil, nil)
}

func (h Host) TidyUpBotMemory(ctx context.Context, botID string) (out bots.TidyUpResult, err error) {
	err = h.doMethod(ctx, http.MethodPost, botPath(botID)+"/memory/tidy", struct{}{}, &out)
	return
}

func (h Host) UndoBotMemoryTidyUp(ctx context.Context, botID string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/memory/undo", struct{}{}, nil)
}

func (h Host) ConfigureBotConnector(ctx context.Context, botID string, cfg bots.ConnectorConfig, secret string) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/connectors", BotConnectorInput{Config: cfg, Secret: secret}, nil)
}

func (h Host) RemoveBotConnector(ctx context.Context, botID string, kind bots.ConnectorKind) error {
	return h.RemoveBotConnectorByID(ctx, botID, kind, "")
}

func (h Host) RemoveBotConnectorByID(ctx context.Context, botID string, kind bots.ConnectorKind, id string) error {
	path := botPath(botID) + "/connectors/" + url.PathEscape(string(kind))
	if id = strings.TrimSpace(id); id != "" {
		path += "?id=" + url.QueryEscape(id)
	}
	return h.doMethod(ctx, http.MethodDelete, path, nil, nil)
}

func (h Host) AllowBlockedBotSender(ctx context.Context, botID string, in BotAllowBlockedInput) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/allow-blocked", in, nil)
}

func (h Host) AddBotAllowedUser(ctx context.Context, botID string, user bots.AllowedUser) error {
	return h.doMethod(ctx, http.MethodPost, botPath(botID)+"/allowed-users", user, nil)
}

func (h Host) KeepOnlyBotOwner(ctx context.Context, botID string) (int, error) {
	var out struct {
		Removed int `json:"removed"`
	}
	err := h.doMethod(ctx, http.MethodPost, botPath(botID)+"/keep-only-owner", struct{}{}, &out)
	return out.Removed, err
}

func (h Host) CreateBotGroup(ctx context.Context, in BotGroupInput) (out bots.BotGroup, err error) {
	err = h.doMethod(ctx, http.MethodPost, "/bots/groups", in, &out)
	return
}

func (h Host) DeleteBotGroup(ctx context.Context, groupID string) error {
	return h.doMethod(ctx, http.MethodDelete, "/bots/groups/"+url.PathEscape(groupID), nil, nil)
}

func (h Host) SendBotGroupMessage(ctx context.Context, groupID, text string) error {
	return h.doMethod(ctx, http.MethodPost, "/bots/groups/"+url.PathEscape(groupID)+"/messages", BotMessageInput{Text: text}, nil)
}

func (h Host) SteerBotGroupMessage(ctx context.Context, groupID, text string) error {
	return h.doMethod(ctx, http.MethodPost, "/bots/groups/"+url.PathEscape(groupID)+"/messages", BotMessageInput{Text: text, Steer: true}, nil)
}

func (h Host) CancelBotGroup(ctx context.Context, groupID string) error {
	return h.doMethod(ctx, http.MethodPost, "/bots/groups/"+url.PathEscape(groupID)+"/cancel", struct{}{}, nil)
}

func (h Host) UpdateBotQueue(ctx context.Context, action string, in BotQueueActionInput) error {
	in.Action = action
	return h.doMethod(ctx, http.MethodPost, "/bots/queue", in, nil)
}
