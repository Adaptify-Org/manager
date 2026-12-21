package direct

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"manager/internal/harness"
)

// Verifies: F1.11, F1.12, S2.7.6. Authorization and argument validation
// must reject a whole proposed batch before even its first tool executes.
func TestPartnerMessagingGrant(t *testing.T) {
	for _, mode := range []string{"valid", "ungranted", "invalid", "revoked", "chat-only"} {
		t.Run(mode, func(t *testing.T) {
			var messages int
			c, n := testEngine(t, func(i int, body string) string {
				if i == 2 {
					if !strings.Contains(body, "peer-answer") {
						t.Error("missing paired tool result")
					}
					return doneReply
				}
				tool := "manager_send"
				args := `{"actor":"reviewer","message":"question"}`
				if mode == "invalid" {
					args = `{"actor":"reviewer","message":"question","sender":"forged"}`
				}
				if mode == "ungranted" {
					tool = "manager_request"
					args = `{"actor":"reviewer","message":"question","reason":"review"}`
				}
				if (mode == "revoked" || mode == "chat-only") && strings.Contains(body, "manager_send") {
					t.Error("leaked tool")
				}
				arg, _ := json.Marshal(args)
				return fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"one","type":"function","function":{"name":"manager_list","arguments":"{}"}},{"id":"two","type":"function","function":{"name":%q,"arguments":%s}}]},"finish_reason":"tool_calls"}]}`, tool, arg)
			})
			if mode != "chat-only" {
				c.live = true
				c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("ran Bash"); return "", nil }}
			}
			chat := &Chat{c: c, Model: "fixture"}
			err := chat.SetMessaging(&ActorMessaging{Actor: "developer", Tools: []string{"list", "send"}, Valid: func(s string) bool { return json.Valid([]byte(s)) }, Call: func(ctx context.Context, tool, raw string) (string, error) { messages++; return "peer-answer", nil }})
			if (mode == "chat-only") != (err != nil) {
				t.Fatal(err)
			}
			if mode == "revoked" {
				if err := chat.SetMessaging(nil); err != nil {
					t.Fatal(err)
				}
			}
			_, err = chat.Submit(t.Context(), "ask", nil)
			if mode == "valid" {
				if err != nil || n.Load() != 2 || messages != 2 || c.Context[0].Results[1].Call.Name != "manager.send" {
					t.Fatal(err, messages, n.Load())
				}
			} else if err == nil || messages != 0 || n.Load() != 1 {
				t.Fatal("dispatched invalid batch", err, messages, n.Load())
			}
		})
	}
}

// Verifies: F1.11, F1.12, S2.7.6.
func TestActorResponderIsolation(t *testing.T) {
	c, calls := testEngine(t, func(i int, body string) string {
		if strings.Contains(body, "private") || strings.Contains(body, "manager_send") || strings.Contains(body, `"name": "bash"`) || !strings.Contains(body, "@image:not-a-file") {
			t.Error("reply was not isolated")
		}
		if i == 1 {
			return doneReply
		}
		return batch("must-not-run")
	})
	c.live = true
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("executed a tool"); return "", nil }}
	c.engine.state.Instructions = "private-guidance"
	c.Context = harness.Context{{Prompt: "private", Answer: "private-answer"}}
	chat := &Chat{c: c, Model: "fixture"}
	chat.Queue("private-queue")
	answer := chat.ActorResponder()
	got, usage, err := answer(t.Context(), "builder", "@image:not-a-file")
	if err != nil || got != "finished" || usage.Input != 376 {
		t.Fatal(got, usage, err)
	}
	if _, _, err := answer(t.Context(), "builder", "@image:not-a-file"); err == nil {
		t.Fatal("allowed a tool in a delegated reply")
	}
	if chat.Pending() != 1 || len(chat.History()) != 1 || chat.Meter().Input != 0 || calls.Load() != 2 {
		t.Fatal("personal state changed")
	}
}

// Verifies: F1.11, S2.7.6. Exercise both non-Chat-Completions adapters.
func TestMessagingAdapters(t *testing.T) {
	for _, proto := range []string{"anthropic", "openai-responses"} {
		t.Run(proto, func(t *testing.T) {
			var n atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				body := string(data)
				i := n.Add(1)
				if !strings.Contains(body, "manager_list") || strings.Contains(body, "manager_send") || i == 2 && !strings.Contains(body, "paired-peer") {
					t.Error("wrong tool or result")
				}
				if proto == "anthropic" {
					out := httptest.NewRecorder()
					messagesFixture(out, i == 1)
					w.Header().Set("Content-Type", "text/event-stream")
					text := strings.ReplaceAll(out.Body.String(), `"name":"bash"`, `"name":"manager_list"`)
					io.WriteString(w, strings.ReplaceAll(text, `{\"command\":\"echo orange\",\"description\":\"Read label\"}`, `{}`))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				output := `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"finished"}]}`
				if i == 1 {
					output = `{"type":"function_call","call_id":"cmd-1","name":"manager_list","arguments":"{}"}`
				}
				fmt.Fprintf(w, `{"id":"resp-1","status":"completed","model":"fixture","output":[%s],"usage":{"input_tokens":60,"output_tokens":5}}`, output)
			}))
			defer s.Close()
			c := &conversation{live: true, Harness: &harness.Harness{Boundaries: harness.Boundaries{MaxToolCalls: 4}}, modelID: "fixture", engine: &engine{base: s.URL, key: "fixture-key", protocol: proto, lookup: func(context.Context) int64 { return 0 }, state: &engineState{}}}
			c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("ran Bash"); return "", nil }}
			chat := &Chat{c: c, Model: c.modelID}
			err := chat.SetMessaging(&ActorMessaging{Actor: "dev", Tools: []string{"list"}, Valid: func(s string) bool { return s == "{}" }, Call: func(ctx context.Context, tool, raw string) (string, error) { return "paired-peer", nil }})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := chat.Submit(t.Context(), "ask", nil); err != nil || n.Load() != 2 {
				t.Fatal(err, n.Load())
			}
		})
	}
}
