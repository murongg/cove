package bots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type failingSecretStore struct {
	*MemorySecretStore
	getErr error
}

func (f *failingSecretStore) Get(key string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	return f.MemorySecretStore.Get(key)
}

func hasActivity(bot *Bot, status, substr string) bool {
	if bot == nil {
		return false
	}
	for _, a := range bot.Activity {
		if (status == "" || a.Status == status) && strings.Contains(strings.ToLower(a.Summary), strings.ToLower(substr)) {
			return true
		}
	}
	return false
}

func TestHandleInboundReplyDeliveryFailureRecorded(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "Scout", OwnerName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{Kind: ConnectorTelegram, Enabled: true}, "tok"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{ID: "tg:42", Name: "alice", Channel: "telegram", Role: "Member"}); err != nil {
		t.Fatal(err)
	}
	replyErr := errors.New("upstream 503 unavailable")
	res, err := mgr.HandleInbound(context.Background(), InboundEvent{
		BotID:        bot.ID,
		Connector:    ConnectorTelegram,
		ChannelLabel: "Telegram DM",
		ExternalKey:  "tg:42",
		SenderID:     "tg:42",
		SenderName:   "alice",
		Text:         "ping",
		ReplyFunc: func(context.Context, string) error {
			return replyErr
		},
	})
	if !res.Allowed {
		t.Fatalf("expected Allowed=true even on reply delivery error, got %+v", res)
	}
	if !errors.Is(err, ErrReplyDelivery) {
		t.Fatalf("expected ErrReplyDelivery, got %v", err)
	}
	if !hasActivity(mgr.BotByID(bot.ID), "error", "upstream 503 unavailable") {
		t.Fatalf("expected error activity entry for reply delivery failure, got %+v", mgr.BotByID(bot.ID).Activity)
	}
}

func TestFeishuSendTextMessageChecksJSONCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":                0,
				"tenant_access_token": "t-synth",
				"expire":              3600,
			})
		case "/open-apis/im/v1/messages":
			// Feishu Open API returns HTTP 200 with a non-zero code on API errors.
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 230001,
				"msg":  "bot not in chat",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "FeishuBot"})
	if err != nil {
		t.Fatal(err)
	}
	fc := NewFeishuConnector(mgr, bot.ID, "cli_test", "sec_test", srv.URL)
	err = fc.SendTextMessage(context.Background(), "oc_1", "hello")
	if err == nil || !strings.Contains(err.Error(), "230001") || !strings.Contains(err.Error(), "bot not in chat") {
		t.Fatalf("expected Feishu JSON code error on HTTP 200, got %v", err)
	}
}

func TestFeishuWSDataPayloadRecordsErrors(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "WSBot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorFeishu,
		Enabled:  true,
		Settings: map[string]string{"app_id": "cli_test"},
	}, "sec_test"); err != nil {
		t.Fatal(err)
	}
	fc := NewFeishuConnector(mgr, bot.ID, "cli_test", "sec_test", "http://127.0.0.1:1")

	// 1. Malformed JSON envelope.
	fc.handleWSDataPayload(context.Background(), []byte(`{bad-json`))
	if !hasActivity(mgr.BotByID(bot.ID), "error", "decode") {
		t.Fatalf("expected decode error activity, got %+v", mgr.BotByID(bot.ID).Activity)
	}

	// 2. Empty/spoofed sender ID inside im.message.receive_v1 event.
	spoofPayload := []byte(`{"header":{"event_type":"im.message.receive_v1"},"event":{"sender":{"sender_id":{"open_id":"owner"}},"message":{"chat_id":"oc_1","content":"{\"text\":\"hi\"}"}}}`)
	fc.handleWSDataPayload(context.Background(), spoofPayload)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hasActivity(mgr.BotByID(bot.ID), "warn", "sender") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !hasActivity(mgr.BotByID(bot.ID), "warn", "sender") {
		t.Fatalf("expected warn activity for spoofed/empty sender ID, got %+v", mgr.BotByID(bot.ID).Activity)
	}
}

func TestFeishuWebhookReturns500OnInternalError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "t-synth", "expire": 3600})
		case "/open-apis/im/v1/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 99991663, "msg": "permission denied"})
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "HookBot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorFeishu,
		Enabled:  true,
		Settings: map[string]string{"app_id": "cli_test", "api_base": srv.URL},
	}, "hook-secret"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{ID: "ou_allowed", Name: "Alice", Channel: "feishu"}); err != nil {
		t.Fatal(err)
	}

	// Authorized sender whose Feishu reply fails with non-zero code must return 500, not 200 {"code":0}.
	raw := `{"header":{"event_type":"im.message.receive_v1"},"event":{"sender":{"sender_id":{"open_id":"ou_allowed"}},"message":{"chat_id":"oc_1","content":"{\"text\":\"hello\"}"}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/bots/"+bot.Slug+"/feishu", strings.NewReader(raw))
	req.Header.Set(WebhookSignatureHeader, SignWebhookPayload("hook-secret", []byte(raw)))
	rec := httptest.NewRecorder()
	mgr.WebhookHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on Feishu reply failure, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Malformed event payload JSON must also return 500 and record activity.
	badEv := `{"header":{"event_type":"im.message.receive_v1"},"event":"not-an-object"}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/bots/"+bot.Slug+"/feishu", strings.NewReader(badEv))
	req2.Header.Set(WebhookSignatureHeader, SignWebhookPayload("hook-secret", []byte(badEv)))
	rec2 := httptest.NewRecorder()
	mgr.WebhookHandler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on malformed Feishu event, got %d body=%s", rec2.Code, rec2.Body.String())
	}
	if !hasActivity(mgr.BotByID(bot.ID), "error", "feishu") {
		t.Fatalf("expected error activity for failed Feishu webhook, got %+v", mgr.BotByID(bot.ID).Activity)
	}
}

func TestTelegramPollOnceOffsetAndErrorObservability(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "TGBot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{Kind: ConnectorTelegram, Enabled: true}, "secret-tg-token-999"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{ID: "tg:777", Name: "alice", Channel: "telegram"}); err != nil {
		t.Fatal(err)
	}

	// 1. Transient HandleInbound error (e.g., unwritable workspace lock) must NOT advance offset past update 201.
	var mode atomic.Int32 // 0=transient fail, 1=reply fail, 2=blocked sender
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/getUpdates"):
			switch mode.Load() {
			case 0:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"result": []map[string]any{
						{"update_id": 201, "message": map[string]any{"message_id": 1, "text": "retry me", "chat": map[string]any{"id": 555}, "from": map[string]any{"id": 777, "username": "alice"}}},
					},
				})
			case 1:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"result": []map[string]any{
						{"update_id": 202, "message": map[string]any{"message_id": 2, "text": "reply fail", "chat": map[string]any{"id": 555}, "from": map[string]any{"id": 777, "username": "alice"}}},
					},
				})
			case 2:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"result": []map[string]any{
						{"update_id": 203, "message": map[string]any{"message_id": 3, "text": "who dis", "chat": map[string]any{"id": 888}, "from": map[string]any{"id": 999, "username": "stranger"}}},
					},
				})
			}
		case strings.Contains(r.URL.Path, "/sendMessage"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
		}
	}))
	defer srv.Close()

	// Point tc at a non-existent bot ID first to trigger a non-auth HandleInbound error.
	tcTransient := NewTelegramConnector(mgr, "missing-bot-id", "secret-tg-token-999", srv.URL)
	_, err = tcTransient.PollOnce(context.Background())
	if err == nil {
		t.Fatal("expected error from PollOnce when HandleInbound fails transiently")
	}
	if tcTransient.offset != 0 {
		t.Fatalf("expected offset to stay 0 on transient HandleInbound failure, got %d", tcTransient.offset)
	}
	if strings.Contains(err.Error(), "secret-tg-token-999") {
		t.Fatalf("bot token leaked in error: %v", err)
	}

	// 2. Reply delivery failure (Telegram HTTP 200 with ok=false): offset MUST advance (no duplicate run),
	// activity records error, and PollOnce surfaces the error.
	mode.Store(1)
	tc := NewTelegramConnector(mgr, bot.ID, "secret-tg-token-999", srv.URL)
	n, err := tc.PollOnce(context.Background())
	if err == nil {
		t.Fatal("expected PollOnce to return error when Telegram sendMessage returns ok=false")
	}
	if n != 1 || tc.offset != 203 {
		t.Fatalf("expected n=1 and offset=203 after accepted message with failed reply, got n=%d offset=%d", n, tc.offset)
	}
	if !hasActivity(mgr.BotByID(bot.ID), "error", "chat not found") {
		t.Fatalf("expected error activity for Telegram sendMessage failure, got %+v", mgr.BotByID(bot.ID).Activity)
	}

	// 3. Unauthorized sender: offset MUST advance past 203 and PollOnce returns err == nil.
	mode.Store(2)
	n, err = tc.PollOnce(context.Background())
	if err != nil || n != 1 || tc.offset != 204 {
		t.Fatalf("expected blocked sender to advance offset cleanly: n=%d offset=%d err=%v", n, tc.offset, err)
	}
}

func TestSchedulerObservabilityAndOneShotRetry(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "SchedBot"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 6, 1, 10, 0, 0, 0, time.UTC)

	// 1. Invalid cron expression: logged once (deduped) instead of silently skipped.
	if _, err := mgr.AddAutomation(bot.ID, Automation{
		Title:    "Broken Cron",
		Trigger:  "Schedule",
		CronExpr: "not-a-valid-cron",
		Enabled:  true,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. External event poller error: recorded once (deduped across repeated polls with same error).
	pollAuto, err := mgr.AddAutomation(bot.ID, Automation{
		Title:       "PR Watcher",
		Trigger:     "Event",
		EventSource: EventGitHubReviewRequested,
		Enabled:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var pollErr error = errors.New("github token expired (401)")
	mgr.Scheduler().SetEventPoller(func(context.Context, *Bot, Automation) ([]ExternalTriggerEvent, error) {
		return nil, pollErr
	})

	// 3. One-shot reminder that encounters a transient failure on first tick, then succeeds on retry.
	onceAuto, err := mgr.AddAutomation(bot.ID, Automation{
		Title:   "Follow Up",
		Trigger: "Reminder",
		Once:    true,
		RunAt:   now.Add(-time.Minute),
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Force a transient failure on one-shot RunAutomation by making bot.json directory read-only during first tick
	// is tricky because UpdateAutomation also saves; instead test directly by making the automation fail on first
	// EvaluateAt when bot is paused mid-tick? No, EvaluateAt checks b.Paused first.
	// Better: simulate transient store error on SaveBot by temporarily replacing bot dir permissions or injecting a failing hook.
	// Even cleaner: remove onceAuto's ID mismatch? No, let's temporarily make the bot directory read-only ONLY for the one-shot test below.
	mgr.Scheduler().EvaluateAt(now)
	mgr.Scheduler().EvaluateAt(now.Add(3 * time.Minute))

	b := mgr.BotByID(bot.ID)
	cronErrCount := 0
	pollErrCount := 0
	for _, a := range b.Activity {
		if a.Status == "error" && strings.Contains(a.Summary, "not-a-valid-cron") {
			cronErrCount++
		}
		if a.Status == "error" && strings.Contains(a.Summary, "github token expired (401)") {
			pollErrCount++
		}
	}
	if cronErrCount != 1 {
		t.Fatalf("expected exactly 1 deduped invalid-cron error activity, got %d (%+v)", cronErrCount, b.Activity)
	}
	if pollErrCount != 1 {
		t.Fatalf("expected exactly 1 deduped poll error activity, got %d (%+v)", pollErrCount, b.Activity)
	}
	// If poll recovers and later fails with a different error, it should record again.
	pollErr = nil
	mgr.Scheduler().EvaluateAt(now.Add(6 * time.Minute))
	pollErr = errors.New("github rate limit (403)")
	mgr.Scheduler().EvaluateAt(now.Add(9 * time.Minute))
	if !hasActivity(mgr.BotByID(bot.ID), "error", "github rate limit (403)") {
		t.Fatalf("expected new poll error after recovery, got %+v", mgr.BotByID(bot.ID).Activity)
	}
	_ = pollAuto
	_ = onceAuto

	// Dedicated test for one-shot reminder transient failure recovery (not permanently poisoned).
	mgr2, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot2, err := mgr2.CreateBot(CreateBotInput{Name: "OnceBot"})
	if err != nil {
		t.Fatal(err)
	}
	rem, err := mgr2.AddAutomation(bot2.ID, Automation{
		Title:   "Transient Reminder",
		Trigger: "Reminder",
		Once:    true,
		RunAt:   now.Add(-time.Minute),
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Replace bot.json with a non-empty directory so SaveBot inside RunAutomation
	// fails transiently on both POSIX and Windows NTFS (where chmod 0500 does not block writes).
	botJSON := filepath.Join(mgr2.Store().BotDir(bot2.Slug), "bot.json")
	origBotJSON, err := os.ReadFile(botJSON)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(botJSON); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(botJSON, "blocker"), 0o700); err != nil {
		t.Fatal(err)
	}
	restoreBotJSON := func() {
		_ = os.RemoveAll(botJSON)
		_ = os.WriteFile(botJSON, origBotJSON, 0o600)
	}
	if n := mgr2.Scheduler().EvaluateAt(now); n != 0 {
		restoreBotJSON()
		t.Fatalf("expected 0 triggered while bot.json is blocked, got %d", n)
	}
	restoreBotJSON()
	// Reminder must still exist (not deleted) AND retry cleanly on next tick instead of being poisoned by lastTick.
	if n := mgr2.Scheduler().EvaluateAt(now.Add(time.Minute)); n != 1 {
		t.Fatalf("expected one-shot reminder to retry and fire once after transient failure cleared, got %d", n)
	}
	for _, a := range mgr2.BotByID(bot2.ID).Automations {
		if a.ID == rem.ID {
			t.Fatalf("expected one-shot reminder %s to be deleted after successful retry", rem.ID)
		}
	}
}

func TestResolveMCPServersSurfacesSecretAndOAuthErrors(t *testing.T) {
	// 1. Secret read failure on auth-requiring MCP connector.
	failSec := &failingSecretStore{
		MemorySecretStore: NewMemorySecretStore(),
		getErr:            errors.New("keychain locked"),
	}
	mgr, err := NewManager(t.TempDir(), failSec)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "MCPBot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorLinear,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.linear.app/mcp"},
	}, ""); err != nil {
		t.Fatal(err)
	}
	_ = mgr.ResolveMCPServers(bot.ID)
	if !hasActivity(mgr.BotByID(bot.ID), "warn", "keychain locked") {
		t.Fatalf("expected warn activity when MCP secret read fails, got %+v", mgr.BotByID(bot.ID).Activity)
	}

	// 2. OAuth refresh failure on expired MCP token.
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh token revoked"}`))
	}))
	defer oauthSrv.Close()

	memSec := NewMemorySecretStore()
	mgr2, err := NewManager(t.TempDir(), memSec)
	if err != nil {
		t.Fatal(err)
	}
	bot2, err := mgr2.CreateBot(CreateBotInput{Name: "OAuthBot"})
	if err != nil {
		t.Fatal(err)
	}
	expiredTok, _ := json.Marshal(MCPOAuthToken{
		AccessToken:   "old-access",
		RefreshToken:  "revoked-refresh",
		TokenEndpoint: oauthSrv.URL + "/token",
		ClientID:      "cove-test",
		ExpiresAt:     time.Now().UTC().Add(-5 * time.Minute),
	})
	if _, err := mgr2.ConfigureConnector(bot2.ID, ConnectorConfig{
		Kind:     ConnectorLinear,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.linear.app/mcp"},
	}, string(expiredTok)); err != nil {
		t.Fatal(err)
	}
	_ = mgr2.ResolveMCPServers(bot2.ID)
	if !hasActivity(mgr2.BotByID(bot2.ID), "warn", "oauth") {
		t.Fatalf("expected warn activity when OAuth refresh fails, got %+v", mgr2.BotByID(bot2.ID).Activity)
	}
}

func TestAddAllowedUserPreservesRawPlatformIDs(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "AllowBot"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Explicit ID preserves exact casing & punctuation (only trimmed).
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{ID: "  U_Mixed_Case_99  ", Name: "Alice", Role: "Member"}); err != nil {
		t.Fatal(err)
	}
	// 2. Feishu user_id added via UI (ID empty, Name contains raw user_id).
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{Name: "Feishu_User_42", Role: "Member", Source: "Channels"}); err != nil {
		t.Fatal(err)
	}
	// 3. Bare numeric Telegram ID added via UI.
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{Name: "987654321", Role: "Member", Source: "Channels"}); err != nil {
		t.Fatal(err)
	}
	// 4. @username added via UI.
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{Name: "@Alice_Dev", Role: "Member", Source: "Channels"}); err != nil {
		t.Fatal(err)
	}

	b := mgr.BotByID(bot.ID)
	foundIDs := map[string]bool{}
	for _, u := range b.WhoCanAsk {
		foundIDs[u.ID] = true
	}
	for _, want := range []string{"U_Mixed_Case_99", "Feishu_User_42", "987654321", "@Alice_Dev"} {
		if !foundIDs[want] {
			t.Fatalf("expected raw ID %q preserved in WhoCanAsk, got %+v", want, b.WhoCanAsk)
		}
	}

	// Verify CheckSender matches manual Feishu user_id and bare numeric Telegram ID.
	if _, ok := CheckSender(b, "feishu", "Feishu_User_42", "display"); !ok {
		t.Fatal("expected Feishu user_id to match CheckSender")
	}
	if _, ok := CheckSender(b, "telegram", "tg:987654321", "display"); !ok {
		t.Fatal("expected bare numeric Telegram ID to match CheckSender")
	}
	// Spoofing via display name must still be rejected.
	if _, ok := CheckSender(b, "telegram", "tg:111111", "987654321"); ok {
		t.Fatal("spoofed Telegram display name should not match")
	}
	if _, ok := CheckSender(b, "feishu", "ou_other", "Feishu_User_42"); ok {
		t.Fatal("spoofed Feishu display name should not match")
	}
}

func TestDiscoverOrcaBotsExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	botDir := filepath.Join(home, ".orca", "bots", "sample-bot")
	if err := os.MkdirAll(botDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botDir, "SOUL.md"), []byte("# Sample Bot\n\nHelpful assistant."), 0o600); err != nil {
		t.Fatal(err)
	}
	cands := DiscoverOrcaBots("~/.orca/bots")
	if len(cands) != 1 || cands[0].Slug != "sample-bot" {
		t.Fatalf("expected tilde path to discover sample-bot, got %+v", cands)
	}
	_ = fmt.Sprintf("%v", cands)
}

func TestResolveMCPServersOAuthPermanentFailureCircuitBreaks(t *testing.T) {
	var calls atomic.Int32
	var reject atomic.Bool
	reject.Store(true)

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if reject.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Invalid refresh token"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "fresh-access-2",
			"refresh_token": "fresh-refresh-2",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	defer oauthSrv.Close()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "CircuitBot"})
	if err != nil {
		t.Fatal(err)
	}
	expiredTok, _ := json.Marshal(MCPOAuthToken{
		AccessToken:   "expired-access",
		RefreshToken:  "revoked-refresh",
		TokenEndpoint: oauthSrv.URL + "/token",
		ClientID:      "cove-test",
		ExpiresAt:     time.Now().UTC().Add(-10 * time.Minute),
	})
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorNotion,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.example.test/mcp", "auth": "oauth2.1"},
	}, string(expiredTok)); err != nil {
		t.Fatal(err)
	}

	// First call hits the token endpoint once, records a warn activity, and omits the dead expired server.
	servers1 := mgr.ResolveMCPServers(bot.ID)
	if calls.Load() != 1 {
		t.Fatalf("first ResolveMCPServers calls = %d, want 1", calls.Load())
	}
	if len(servers1) != 0 {
		t.Fatalf("expected expired permanently-failed OAuth server omitted, got %+v", servers1)
	}
	warnCount1 := len(mgr.BotByID(bot.ID).Activity)
	if !hasActivity(mgr.BotByID(bot.ID), "warn", "invalid_grant") {
		t.Fatalf("expected invalid_grant warn activity, got %+v", mgr.BotByID(bot.ID).Activity)
	}

	// Subsequent calls with the same revoked refresh token must circuit-break without network I/O or log spam.
	servers2 := mgr.ResolveMCPServers(bot.ID)
	if calls.Load() != 1 {
		t.Fatalf("second ResolveMCPServers should circuit-break; calls = %d, want 1", calls.Load())
	}
	if len(servers2) != 0 {
		t.Fatalf("expected expired permanently-failed OAuth server still omitted, got %+v", servers2)
	}
	if got := len(mgr.BotByID(bot.ID).Activity); got != warnCount1 {
		t.Fatalf("expected no duplicate warn activity after circuit break, got %d vs %d", got, warnCount1)
	}

	// Re-authorizing with a new refresh token immediately clears the circuit breaker and refreshes cleanly.
	reject.Store(false)
	newTok, _ := json.Marshal(MCPOAuthToken{
		AccessToken:   "short-lived-access",
		RefreshToken:  "valid-refresh-new",
		TokenEndpoint: oauthSrv.URL + "/token",
		ClientID:      "cove-test",
		ExpiresAt:     time.Now().UTC().Add(10 * time.Second),
	})
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorNotion,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.example.test/mcp", "auth": "oauth2.1"},
	}, string(newTok)); err != nil {
		t.Fatal(err)
	}
	servers3 := mgr.ResolveMCPServers(bot.ID)
	if calls.Load() != 2 {
		t.Fatalf("expected refresh after re-authorization; calls = %d, want 2", calls.Load())
	}
	if len(servers3) != 1 {
		t.Fatalf("expected 1 MCP server after re-auth, got %+v", servers3)
	}
	hdrs, _ := servers3[0]["headers"].(map[string]string)
	if hdrs["Authorization"] != "Bearer fresh-access-2" {
		t.Fatalf("expected refreshed bearer token, got %+v", hdrs)
	}
}

func TestResolveMCPServersOAuthTransientFailureBackoff(t *testing.T) {
	var calls atomic.Int32
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`service unavailable`))
	}))
	defer oauthSrv.Close()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "BackoffBot"})
	if err != nil {
		t.Fatal(err)
	}
	nearExpiryTok, _ := json.Marshal(MCPOAuthToken{
		AccessToken:   "still-valid-access",
		RefreshToken:  "refresh-1",
		TokenEndpoint: oauthSrv.URL + "/token",
		ClientID:      "cove-test",
		ExpiresAt:     time.Now().UTC().Add(30 * time.Second),
	})
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorNotion,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.example.test/mcp", "auth": "oauth2.1"},
	}, string(nearExpiryTok)); err != nil {
		t.Fatal(err)
	}

	servers1 := mgr.ResolveMCPServers(bot.ID)
	if calls.Load() != 1 {
		t.Fatalf("first calls = %d, want 1", calls.Load())
	}
	// Access token has not expired yet, so it should still be passed on transient refresh error.
	if len(servers1) != 1 {
		t.Fatalf("expected 1 MCP server while access token still valid, got %+v", servers1)
	}
	_ = mgr.ResolveMCPServers(bot.ID)
	if calls.Load() != 1 {
		t.Fatalf("expected transient failure backoff to skip immediate retry; calls = %d, want 1", calls.Load())
	}
}

func TestResolveMCPServersSerializesConcurrentOAuthRefresh(t *testing.T) {
	var calls atomic.Int32
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			close(firstEntered)
			<-releaseFirst
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "rotated-access-2",
				"refresh_token": "rotated-refresh-2",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
			return
		}
		// Simulate strict single-use rotating refresh tokens rejecting concurrent reuse.
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Refresh token already used"}`))
	}))
	defer oauthSrv.Close()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "SerialBot"})
	if err != nil {
		t.Fatal(err)
	}
	expTok, _ := json.Marshal(MCPOAuthToken{
		AccessToken:   "old-access",
		RefreshToken:  "single-use-refresh-1",
		TokenEndpoint: oauthSrv.URL + "/token",
		ClientID:      "cove-test",
		ExpiresAt:     time.Now().UTC().Add(-1 * time.Minute),
	})
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorNotion,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.example.test/mcp", "auth": "oauth2.1"},
	}, string(expTok)); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	results := make([][]map[string]any, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		results[0] = mgr.ResolveMCPServers(bot.ID)
	}()
	<-firstEntered
	go func() {
		defer wg.Done()
		results[1] = mgr.ResolveMCPServers(bot.ID)
	}()
	close(releaseFirst)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("expected concurrent OAuth refreshes to serialize into 1 HTTP call, got %d", calls.Load())
	}
	for i, servers := range results {
		if len(servers) != 1 {
			t.Fatalf("caller %d expected 1 server, got %+v", i, servers)
		}
		hdrs, _ := servers[0]["headers"].(map[string]string)
		if hdrs["Authorization"] != "Bearer rotated-access-2" {
			t.Fatalf("caller %d expected rotated token, got %+v", i, hdrs)
		}
	}
}

func TestResolveMCPServersContextCancelSkipsWarnAndBackoff(t *testing.T) {
	var calls atomic.Int32
	entered := make(chan struct{})
	stopSrv := make(chan struct{})
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-r.Context().Done():
			case <-stopSrv:
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "recovered-access",
			"refresh_token": "recovered-refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	defer func() {
		close(stopSrv)
		oauthSrv.Close()
	}()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "CancelBot"})
	if err != nil {
		t.Fatal(err)
	}
	expTok, _ := json.Marshal(MCPOAuthToken{
		AccessToken:   "old-access",
		RefreshToken:  "refresh-cancel",
		TokenEndpoint: oauthSrv.URL + "/token",
		ClientID:      "cove-test",
		ExpiresAt:     time.Now().UTC().Add(-1 * time.Minute),
	})
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorNotion,
		Enabled:  true,
		Settings: map[string]string{"url": "https://mcp.example.test/mcp", "auth": "oauth2.1"},
	}, string(expTok)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = mgr.ResolveMCPServersContext(ctx, bot.ID)
	}()
	<-entered
	cancel()
	<-done

	if hasActivity(mgr.BotByID(bot.ID), "warn", "oauth") {
		t.Fatalf("cancelled refresh must not log warn activity, got %+v", mgr.BotByID(bot.ID).Activity)
	}
	// A subsequent non-cancelled call must still attempt refresh and succeed.
	servers := mgr.ResolveMCPServersContext(context.Background(), bot.ID)
	if calls.Load() != 2 || len(servers) != 1 {
		t.Fatalf("expected recovery after cancel; calls=%d servers=%+v", calls.Load(), servers)
	}
}

func TestAppendChatMessageOnlyPersistsChatsSidecar(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "FastSaveBot"})
	if err != nil {
		t.Fatal(err)
	}
	dir := mgr.Store().BotDir(bot.Slug)
	metaPath := filepath.Join(dir, "bot.json")
	past := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(metaPath, past, past); err != nil {
		t.Fatal(err)
	}
	// Simulate an external sandboxed writer adding an automation without touching bot.json.
	autoPath := filepath.Join(dir, "automations.json")
	if err := os.WriteFile(autoPath, []byte(`[{"id":"au-ext","title":"External","enabled":true}]`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := mgr.AppendChatMessage(bot.ID, bot.Chats[0].ID, BotMessage{
		Kind: "user",
		Text: "Fast message",
	}); err != nil {
		t.Fatalf("AppendChatMessage: %v", err)
	}

	info, err := os.Stat(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatalf("AppendChatMessage rewrote bot.json (mtime changed from %v to %v)", past, info.ModTime())
	}
	rawAuto, err := os.ReadFile(autoPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAuto), "au-ext") {
		t.Fatalf("AppendChatMessage clobbered automations.json: %s", string(rawAuto))
	}
}
