package bots

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func buildRawFeishuFrame(seqID, logID uint64, service, method int32, headers [][2]string, payloadEncoding, payloadType string, payload []byte, logIDNew string) []byte {
	var out []byte
	out = appendPBVarintField(out, 1, seqID)
	out = appendPBVarintField(out, 2, logID)
	out = appendPBVarintField(out, 3, uint64(service))
	out = appendPBVarintField(out, 4, uint64(method))
	for _, kv := range headers {
		var hdr []byte
		hdr = appendPBBytesField(hdr, 1, []byte(kv[0]))
		hdr = appendPBBytesField(hdr, 2, []byte(kv[1]))
		out = appendPBBytesField(out, 5, hdr)
	}
	if payloadEncoding != "" {
		out = appendPBBytesField(out, 6, []byte(payloadEncoding))
	}
	if payloadType != "" {
		out = appendPBBytesField(out, 7, []byte(payloadType))
	}
	if len(payload) > 0 {
		out = appendPBBytesField(out, 8, payload)
	}
	if logIDNew != "" {
		out = appendPBBytesField(out, 9, []byte(logIDNew))
	}
	return out
}

func decodeAllFeishuHeaderPairs(b []byte) (headers map[string]string, payloadEncoding, payloadType, logIDNew string) {
	headers = map[string]string{}
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			break
		}
		b = b[n:]
		fieldNum := tag >> 3
		wireType := tag & 0x7
		switch wireType {
		case 0:
			_, m := binary.Uvarint(b)
			if m <= 0 {
				return
			}
			b = b[m:]
		case 2:
			l, m := binary.Uvarint(b)
			if m <= 0 || uint64(len(b[m:])) < l {
				return
			}
			chunk := b[m : m+int(l)]
			b = b[m+int(l):]
			switch fieldNum {
			case 5:
				k, v := decodeFeishuHeader(chunk)
				if k != "" {
					headers[k] = v
				}
			case 6:
				payloadEncoding = string(chunk)
			case 7:
				payloadType = string(chunk)
			case 9:
				logIDNew = string(chunk)
			}
		default:
			return
		}
	}
	return
}

func TestFeishuAckFramePreservesHeadersAndFields(t *testing.T) {
	rawIn := buildRawFeishuFrame(
		42, 777, 100, 1,
		[][2]string{
			{"type", "event"},
			{"message_id", "ws_msg_1"},
			{"trace_id", "trace_abc"},
			{"instance_id", "inst_xyz"},
			{"sum", "1"},
			{"seq", "0"},
		},
		"utf-8",
		"json",
		[]byte(`{"header":{"event_id":"ev_1"}}`),
		"log_new_999",
	)

	in := decodeFeishuFrame(rawIn)
	ackBytes := encodeFeishuAckFrame(in, `{"code":200}`)
	ack := decodeFeishuFrame(ackBytes)
	hdrs, enc, typ, logIDNew := decodeAllFeishuHeaderPairs(ackBytes)

	if ack.SeqID != 42 || ack.LogID != 777 || ack.Service != 100 || ack.Method != 1 {
		t.Fatalf("ack header fields mismatch: %+v", ack)
	}
	if string(ack.Payload) != `{"code":200}` {
		t.Fatalf("ack payload = %q, want {\"code\":200}", string(ack.Payload))
	}
	for _, want := range [][2]string{
		{"type", "event"},
		{"message_id", "ws_msg_1"},
		{"trace_id", "trace_abc"},
		{"instance_id", "inst_xyz"},
		{"sum", "1"},
		{"seq", "0"},
	} {
		if got := hdrs[want[0]]; got != want[1] {
			t.Fatalf("ack header %q = %q, want %q (all headers=%v)", want[0], got, want[1], hdrs)
		}
	}
	if _, ok := hdrs["biz_rt"]; !ok {
		t.Fatalf("expected biz_rt header in ack, got %v", hdrs)
	}
	if enc != "utf-8" || typ != "json" || logIDNew != "log_new_999" {
		t.Fatalf("preserved fields mismatch: encoding=%q type=%q logIDNew=%q", enc, typ, logIDNew)
	}
}

func TestFeishuWebSocketAckAndDeduplication(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "FeishuDedupBot"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{ID: "ou_allowed_1", Name: "Owner", Channel: "feishu"}); err != nil {
		t.Fatal(err)
	}

	var execCalls atomic.Int32
	var replyCalls atomic.Int32
	replyTexts := make(chan string, 8)
	mgr.SetExecutor(func(_ context.Context, _ *Bot, prompt, _ string) (string, error) {
		n := execCalls.Add(1)
		return fmt.Sprintf("reply-%d:%s", n, strings.TrimSpace(prompt)), nil
	})

	ackCh := make(chan []byte, 8)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	mux := http.NewServeMux()
	mux.HandleFunc("/callback/ws/endpoint", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"code":0,"data":{"URL":"ws://%s/ws"}}`, r.Host)
	})
	mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"tenant_access_token":"t-dedup","expire":600}`)
	})
	mux.HandleFunc("/open-apis/im/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		replyCalls.Add(1)
		replyTexts <- req.Content
		fmt.Fprint(w, `{"code":0}`)
	})
	mux.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) {
		pushes := []struct {
			seq     uint64
			eventID string
			msgID   string
			text    string
		}{
			{1, "ev_dup_1", "om_dup_1", "first delivery"},
			{2, "ev_dup_1", "om_dup_1", "retry with same event_id and message_id"},
			{3, "ev_dup_2", "om_dup_1", "retry with new event_id but same message_id"},
			{4, "ev_new_3", "om_new_2", "genuinely new message"},
		}
		for _, p := range pushes {
			contentJSON, _ := json.Marshal(map[string]string{"text": p.text})
			payload, _ := json.Marshal(map[string]any{
				"schema": "2.0",
				"header": map[string]any{
					"event_id":   p.eventID,
					"event_type": "im.message.receive_v1",
				},
				"event": map[string]any{
					"sender": map[string]any{
						"sender_id": map[string]string{"open_id": "ou_allowed_1"},
					},
					"message": map[string]string{
						"message_id": p.msgID,
						"chat_id":    "oc_chat_1",
						"chat_type":  "p2p",
						"content":    string(contentJSON),
					},
				},
			})
			frameBytes := buildRawFeishuFrame(
				p.seq, 500+p.seq, 12, 1,
				[][2]string{
					{"type", "event"},
					{"message_id", p.msgID},
					{"instance_id", "inst_gw_1"},
					{"trace_id", fmt.Sprintf("trace_%d", p.seq)},
					{"sum", "1"},
					{"seq", "0"},
				},
				"", "json", []byte(payload), fmt.Sprintf("lognew_%d", p.seq),
			)
			if err := websocket.Message.Send(ws, frameBytes); err != nil {
				return
			}
			var ackRaw []byte
			if err := websocket.Message.Receive(ws, &ackRaw); err != nil {
				return
			}
			ackCh <- ackRaw
		}
		<-ctx.Done()
	}))

	srv := httptest.NewServer(mux)
	defer srv.Close()

	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorFeishu,
		Enabled:  true,
		Settings: map[string]string{"app_id": "cli_dedup", "api_base": srv.URL},
	}, "sec_dedup"); err != nil {
		t.Fatal(err)
	}

	mgr.Connectors().Start(ctx)
	defer mgr.Connectors().Stop()

	// All 4 pushed WS frames must receive valid ACK frames echoing incoming headers + biz_rt.
	for i := 1; i <= 4; i++ {
		select {
		case raw := <-ackCh:
			ack := decodeFeishuFrame(raw)
			hdrs, _, _, logIDNew := decodeAllFeishuHeaderPairs(raw)
			if ack.SeqID != uint64(i) || ack.Method != 1 || string(ack.Payload) != `{"code":200}` {
				t.Fatalf("frame %d bad ack: %+v payload=%q", i, ack, string(ack.Payload))
			}
			if hdrs["instance_id"] != "inst_gw_1" || hdrs["trace_id"] != fmt.Sprintf("trace_%d", i) || hdrs["biz_rt"] == "" {
				t.Fatalf("frame %d missing required ack headers: %v", i, hdrs)
			}
			if logIDNew != fmt.Sprintf("lognew_%d", i) {
				t.Fatalf("frame %d LogIDNew = %q, want lognew_%d", i, logIDNew, i)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for ACK %d", i)
		}
	}

	// Exactly 2 replies should be sent: one for om_dup_1 and one for om_new_2.
	for i := 0; i < 2; i++ {
		select {
		case <-replyTexts:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for reply %d", i+1)
		}
	}
	// Give any stray duplicate goroutine a moment to surface if dedup failed.
	time.Sleep(80 * time.Millisecond)
	if got := execCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 agent executions after dedup, got %d", got)
	}
	if got := replyCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 Feishu replies after dedup, got %d", got)
	}
}

func TestFeishuWebhookDeduplication(t *testing.T) {
	var replyCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "tenant_access_token"):
			fmt.Fprint(w, `{"code":0,"tenant_access_token":"t-hook","expire":600}`)
		case strings.Contains(r.URL.Path, "/im/v1/messages"):
			replyCalls.Add(1)
			fmt.Fprint(w, `{"code":0}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(t.TempDir(), NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	bot, err := mgr.CreateBot(CreateBotInput{Name: "HookDedupBot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ConfigureConnector(bot.ID, ConnectorConfig{
		Kind:     ConnectorFeishu,
		Enabled:  true,
		Settings: map[string]string{"app_id": "cli_hook", "api_base": srv.URL},
	}, "hook-secret"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.AddAllowedUser(bot.ID, AllowedUser{ID: "ou_hook", Name: "Owner", Channel: "feishu"}); err != nil {
		t.Fatal(err)
	}

	var execCalls atomic.Int32
	mgr.SetExecutor(func(_ context.Context, _ *Bot, prompt, _ string) (string, error) {
		execCalls.Add(1)
		return "ok", nil
	})

	raw := `{"header":{"event_id":"ev_hook_1","event_type":"im.message.receive_v1"},"event":{"sender":{"sender_id":{"open_id":"ou_hook"}},"message":{"message_id":"om_hook_1","chat_id":"oc_1","content":"{\"text\":\"ping\"}"}}}`
	for attempt := 1; attempt <= 2; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/api/bots/"+bot.Slug+"/feishu", strings.NewReader(raw))
		req.Header.Set(WebhookSignatureHeader, SignWebhookPayload("hook-secret", []byte(raw)))
		rec := httptest.NewRecorder()
		mgr.WebhookHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("attempt %d: status=%d body=%s", attempt, rec.Code, rec.Body.String())
		}
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected 1 execution for duplicate webhook event, got %d", got)
	}
	if got := replyCalls.Load(); got != 1 {
		t.Fatalf("expected 1 reply for duplicate webhook event, got %d", got)
	}
}
