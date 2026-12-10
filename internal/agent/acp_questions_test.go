package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const mockACPForm = `{"mode":"form","sessionId":"mock","message":"Questions","requestedSchema":{"type":"object","properties":{
	"q0":{"type":"string","description":"Which color?","oneOf":[{"const":"amber","title":"Amber (Recommended)"},{"const":"blue","title":"Blue"}]},
	"q0_custom":{"type":"string","title":"Color (other)"},
	"q1":{"type":"array","description":"Which sizes?","items":{"anyOf":[{"const":"s","title":"Small"},{"const":"l","title":"Large"}]}},
	"q1_custom":{"type":"string","title":"Sizes (other)"},
	"q2":{"type":"string","description":"Any notes?"}
},"required":["q2"]}}`

func TestACPQuestionWire(t *testing.T) {
	mode := os.Getenv("COVE_ACP_QUESTION_WIRE")
	if mode == "" {
		return
	}
	const envelope = `{"jsonrpc":"2.0",`
	scan := bufio.NewScanner(os.Stdin)
	var promptID json.RawMessage
	for scan.Scan() {
		var message acpMessage
		if err := json.Unmarshal(scan.Bytes(), &message); err != nil {
			os.Exit(91)
		}
		switch message.Method {
		case "initialize":
			if !strings.Contains(string(message.Params), `"elicitation":{"form":{}}`) {
				os.Exit(92)
			}
			fmt.Printf(envelope+"\"id\":%s,\"result\":{\"protocolVersion\":1}}\n", message.ID)
		case "session/new":
			fmt.Printf(envelope+"\"id\":%s,\"result\":{\"sessionId\":\"mock\"}}\n", message.ID)
		case "session/prompt":
			promptID = message.ID
			if mode == "form" {
				fmt.Println(envelope + `"id":"question","method":"elicitation/create","params":` + strings.ReplaceAll(mockACPForm, "\n", "") + "}")
			} else {
				fmt.Println(envelope + `"id":"question","method":"session/request_permission","params":{"sessionId":"mock","toolCall":{"toolCallId":"clarify-mock","title":"Which color?","kind":"other"},"options":[{"optionId":"choice-0","kind":"allow_once","name":"Amber"},{"optionId":"choice-1","kind":"allow_once","name":"Blue"},{"optionId":"skip","kind":"reject_once","name":"Skip"}]}}`)
			}
		case "":
			if string(message.ID) != `"question"` {
				continue
			}
			fmt.Printf(envelope+"\"method\":\"session/update\",\"params\":{\"sessionId\":\"mock\",\"update\":{\"sessionUpdate\":\"agent_message_chunk\",\"content\":{\"type\":\"text\",\"text\":%q}}}}\n", string(message.Result))
			fmt.Printf(envelope+"\"id\":%s,\"result\":{\"stopReason\":\"end_turn\"}}\n", promptID)
		}
	}
	os.Exit(0)
}

func TestACPQuestionsReplyOnTheSameTurn(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider Provider
		answers  []QuestionAnswer
		wire     string
	}{
		{"form", ProviderOpenCode, []QuestionAnswer{{Selected: []int{1}}, {Selected: []int{0, 1}, Other: "Medium"}, {Other: "Synthetic note"}}, `{"action":"accept","content":{"q0":"blue","q1":["s","l"],"q1_custom":"Medium","q2":"Synthetic note"}}`},
		{"permission-fallback", ProviderHermes, []QuestionAnswer{{Selected: []int{1}}}, `{"outcome":{"optionId":"choice-1","outcome":"selected"}}`},
	} {
		for _, runner := range []struct {
			name string
			pool *acpSessionPool
		}{
			{"single", nil},
			{"pooled", newACPSessionPool()},
		} {
			if runner.pool != nil {
				defer runner.pool.CloseAll()
			}
			t.Run(tc.name+"/"+runner.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				events := make(chan Event, 32)
				handle, err := startACPWithPool(ctx, runner.pool, os.Args[0], acpConfig{
					Args:     []string{"-test.run=^TestACPQuestionWire$"},
					ExtraEnv: []string{"COVE_ACP_QUESTION_WIRE=" + tc.name},
				}, RunRequest{Provider: tc.provider, ThreadID: "mock-thread", Prompt: "Synthetic question", WorktreePath: t.TempDir()}, func(ev Event) { events <- ev })
				if err != nil {
					t.Fatal(err)
				}
				defer handle.Cancel()
				var response string
				for {
					select {
					case ev := <-events:
						switch ev.Kind {
						case EventApproval:
							t.Fatal("a clarification appeared as approval")
						case EventQuestions:
							if ev.QuestionRequest == nil || len(ev.Questions) != len(tc.answers) || !ev.QuestionRequest.Pending() {
								t.Fatalf("unexpected questionnaire: %+v", ev.Questions)
							}
							if ev.QuestionRequest.Reply([]QuestionAnswer{}) || !ev.QuestionRequest.Reply(tc.answers) || ev.QuestionRequest.Reply(tc.answers) {
								t.Fatal("question reply must validate answers and accept exactly one response")
							}
						case EventText:
							response += ev.Text
						case EventError:
							t.Fatal(ev.Err)
						case EventDone:
							if response != tc.wire {
								t.Fatalf("response = %q, want %q", response, tc.wire)
							}
							return
						}
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
			})
		}
	}
}

func TestHermesElicitationAnswers(t *testing.T) {
	for _, tc := range []struct {
		schema string
		answer QuestionAnswer
		value  any
	}{
		{`{"type":"string"}`, QuestionAnswer{Other: "Blue"}, "Blue"},
		{`{"type":"string","enum":["Amber","Blue"]}`, QuestionAnswer{Selected: []int{1}}, "Blue"},
		{`{"type":"array","items":{"type":"string","enum":["Amber","Blue"]}}`, QuestionAnswer{Selected: []int{0, 1}}, []string{"Amber", "Blue"}},
	} {
		items, prepare := parseACPForm(json.RawMessage(`{"mode":"form","message":"Which colors?","requestedSchema":{"type":"object","required":["answer"],"properties":{"answer":` + tc.schema + `}}}`))
		if len(items) != 1 || items[0].Prompt != "Which colors?" {
			t.Fatalf("items: %+v", items)
		}
		response, ok := prepare([]QuestionAnswer{tc.answer})
		if !ok || !reflect.DeepEqual(response, map[string]any{"action": "accept", "content": map[string]any{"answer": tc.value}}) {
			t.Fatalf("response: %+v, ok: %v", response, ok)
		}
	}
}
