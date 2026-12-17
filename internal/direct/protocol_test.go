package direct

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"manager/internal/harness"
)

func messagesFixture(w http.ResponseWriter, tool bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	emit := func(kind, fields string) { fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, fields) }
	emit("message_start", `"message":{"id":"msg_1","type":"message","model":"test","role":"assistant","content":[],"stop_reason":null,"usage":{"input_tokens":20,"cache_read_input_tokens":30,"cache_creation_input_tokens":10,"output_tokens":0}}`)
	reason := "end_turn"
	if tool {
		reason = "tool_use"
		emit("content_block_start", `"index":0,"content_block":{"type":"tool_use","id":"cmd-1","name":"bash","input":{}}`)
		emit("content_block_delta", `"index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"echo orange\",\"description\":\"Read label\"}"}`)
	} else {
		emit("content_block_start", `"index":0,"content_block":{"type":"text","text":""}`)
		emit("content_block_delta", `"index":0,"delta":{"type":"text_delta","text":"finished"}`)
	}
	emit("content_block_stop", `"index":0`)
	emit("message_delta", `"delta":{"stop_reason":"`+reason+`","stop_sequence":null},"usage":{"output_tokens":5}`)
	emit("message_stop", `"usage":{"output_tokens":5}`)
}

// Verifies: S2.7.6.
func TestExplicitProtocols(t *testing.T) {
	for _, protocol := range []string{"anthropic", "openai-responses"} {
		t.Run(protocol, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var n atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if protocol == "anthropic" {
					if r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != "fixture-key" || r.Header.Get("Authorization") != "" {
						t.Error("unexpected messages route or credential")
					}
				} else {
					if r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("X-Api-Key") != "" {
						t.Error("unexpected response credential")
					}
					if r.URL.Path == "/v1/models" {
						io.WriteString(w, `{"data":[]}`)
						return
					}
					if r.URL.Path != "/v1/responses" {
						t.Error("wrong responses route")
					}
				}
				i := n.Add(1)
				b, _ := io.ReadAll(r.Body)
				body := string(b)
				if i > 1 && (!strings.Contains(body, "exit=0") || !strings.Contains(body, "cmd-1")) {
					t.Error("missing paired tool result")
				}
				if protocol == "anthropic" {
					messagesFixture(w, i == 1)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				output := `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"finished"}]}`
				if i == 1 {
					output = `{"type":"function_call","call_id":"cmd-1","name":"bash","arguments":"{\"command\":\"echo orange\",\"description\":\"Read label\"}"}`
				}
				fmt.Fprintf(w, `{"id":"resp-1","status":"completed","model":"fixture","output":[%s],"usage":{"input_tokens":60,"input_tokens_details":{"cached_tokens":30},"output_tokens":5}}`, output)
			}))
			defer s.Close()
			t.Setenv("MANAGER_BASE_URL", s.URL+"/v1")
			t.Setenv("MANAGER_MODEL", "fixture")
			t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
			t.Setenv("MANAGER_API_KEY", "")
			if err := Run([]string{"--provider", protocol, "-p", "ask"}); err == nil {
				t.Fatal("borrowed key")
			}
			t.Setenv("MANAGER_API_KEY", "fixture-key")
			for _, args := range [][]string{{"--shell", "-p", "go"}, {"--shell", "-c", "-p", "follow up"}} {
				if err := Run(append([]string{"--provider", protocol}, args...)); err != nil {
					t.Fatal(err)
				}
			}
			if err := Run([]string{"--shell", "-c", "-p", "wrong"}); err == nil {
				t.Fatal("crossed protocols")
			}
			session, err := openSession(protocol+":local-shell", "", "", true)
			if err != nil {
				t.Fatal(err)
			}
			defer session.close()
			tokens := session.saved.Transcript.Last
			if tokens.Input != 60 || !tokens.CacheKnown || tokens.Cached != 30 || n.Load() != 3 {
				t.Fatal(tokens, n.Load())
			}
			c := conversation{engine: &engine{state: session.saved.Engine}, Harness: new(harness.Harness)}
			if text, err := c.engineContext("/context"); err != nil || !strings.Contains(text, "exit=0") || !strings.Contains(text, "finished") {
				t.Fatal(text, err)
			}
		})
	}
}
