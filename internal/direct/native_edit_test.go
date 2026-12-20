package direct

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"manager/internal/harness"
)

func TestNativeEditWire(t *testing.T) {
	for _, protocol := range []string{"openai-responses", "anthropic"} {
		for _, mode := range []string{"note", "refs", "reject", "forged", "failed"} {
			t.Run(protocol+"/"+mode, func(t *testing.T) {
				c, _ := testEngine(t, func(int, string) string { return doneReply })
				c.engine.protocol = protocol
				c.live = true
				var calls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					n := calls.Add(1)
					data, _ := io.ReadAll(r.Body)
					body := string(data)
					if !strings.Contains(body, "MANAGER_TRANSCRIPT") {
						t.Error("editor not advertised")
					}
					if n >= 2 {
						for _, v := range []string{"effect-once", "queued-later", "current-request"} {
							if strings.Count(body, v) != 1 {
								t.Errorf("request %d lost or duplicated %s", n, v)
							}
						}
						proposed := mode == "note" || mode == "refs" || mode == "reject" && n == 2
						if strings.Contains(body, "short-replay") != proposed || strings.Contains(body, "original-goal") == proposed || strings.Contains(body, "made-up-user") {
							t.Errorf("request %d wrong replay", n)
						}
						if n == 2 && mode == "reject" {
							http.Error(w, `{"error":{"message":"invalid messages"}}`, 400)
							return
						}
						if n == 2 && mode == "forged" && !strings.Contains(body, "edit rejected") {
							t.Error("missing rejection")
						}
					}
					if protocol == "anthropic" {
						messagesFixture(w, n == 1)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					output := `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"finished"}]}`
					if n == 1 {
						output = `{"type":"function_call","call_id":"cmd-1","name":"bash","arguments":"{\"command\":\"echo orange\",\"description\":\"Read label\"}"}`
					}
					fmt.Fprintf(w, `{"id":"resp-1","status":"completed","model":"fixture","output":[%s],"usage":{"input_tokens":60,"input_tokens_details":{"cached_tokens":30},"output_tokens":5}}`, output)
				}))
				defer srv.Close()
				c.engine.base = srv.URL + "/v1"
				ran := 0
				queued := false
				c.pending = func() []string {
					if queued {
						return nil
					}
					queued = true
					return []string{"queued-later"}
				}
				dir := c.Boundaries.TranscriptDir
				c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
					ran++
					path := filepath.Join(dir, "transcript.json")
					raw, err := os.ReadFile(path)
					if err != nil || strings.Contains(string(raw), "current-request") || !strings.Contains(string(raw), "original-goal") || !strings.Contains(string(raw), `"ref":"m1"`) || strings.Contains(string(raw), "cmd-1") {
						t.Errorf("wrong prefix %s %v", raw, err)
					}
					text := "short-replay"
					exit := "exit=0\n"
					switch mode {
					case "refs":
						text = `{"items":[{"text":"short-replay"}]}`
					case "forged":
						text = `{"items":[{"role":"user","content":"made-up-user"}]}`
					default:
						path = filepath.Join(dir, "context.txt")
					}
					if mode == "failed" {
						exit = "exit=1\n"
					}
					return exit + "effect-once", os.WriteFile(path, []byte(text), 0600)
				}}
				c.engine.state.Items = `[{"role":"user","content":[{"type":"text","text":"original-goal"}]}]`
				if protocol == "openai-responses" {
					c.engine.state.Items = `[{"type":"message","role":"user","content":[{"type":"input_text","text":"original-goal"}]}]`
				}
				c.engine.state.Meta = `{"turn":0,"model_calls":0}`
				// Exercise the same editor on a real imported replay, not just
				// transcripts created by this provider.
				if mode == "refs" {
					t0 := harness.Transcript{History: harness.Context{{Prompt: "original-goal", Answer: "previous reply"}}}
					imported, err := c.transferReplay(&t0, protocol)
					if err != nil {
						t.Fatal(err)
					}
					if err = c.Resume(t0); err != nil {
						t.Fatal(err)
					}
					c.engine.state = imported
				}
				c.report = func(u Update) {
					if u.Budget != nil && !strings.Contains(u.Budget.ReplayEditing, "group references") {
						t.Error("missing edit capability")
					}
				}
				if _, err := c.submitEngine(t.Context(), "current-request"); err != nil {
					t.Fatal(err)
				}
				if ran != 1 || calls.Load() != 2 && mode != "reject" || calls.Load() != 3 && mode == "reject" {
					t.Fatal(ran, calls.Load())
				}
				if mode != "refs" && mode != "note" {
					if strings.Contains(c.engine.state.Meta, "short-replay") {
						t.Error("rejected revision persisted")
					}
					return
				}
				if !strings.Contains(c.engine.state.Original, "original-goal") || !strings.Contains(c.engine.state.Meta, "manager_transcript_history") {
					t.Fatal("missing original history")
				}
				raw, _ := json.Marshal(c.engine.state)
				c.engine.state = &engineState{}
				if err := json.Unmarshal(raw, c.engine.state); err != nil {
					t.Fatal(err)
				}
				if _, err := c.submitEngine(t.Context(), "continue"); err != nil {
					t.Fatal(err)
				}
				chat := Chat{c: c}
				if _, err := chat.Inspect("/context restore"); err != nil || !strings.Contains(c.engine.state.Items, "original-goal") || strings.Contains(c.engine.state.Items, "short-replay") || ran != 1 {
					t.Fatal("restore", err)
				}
			})
		}
	}
}

func TestProjectionGrantAndFailure(t *testing.T) {
	c, calls := testEngine(t, func(n int, body string) string {
		if n == 1 {
			return batch("work")
		}
		if !strings.Contains(body, "Replay files unavailable") {
			t.Error("missing fallback notice")
		}
		return doneReply
	})
	c.live = true
	dir := c.Boundaries.TranscriptDir
	for _, protocol := range []string{"chatgpt", "openai-responses", "anthropic", claudeProtocol} {
		c.engine.protocol = protocol
		c.Boundaries.AllowCompact = true
		c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { return "", nil }}
		if !c.canEditTranscript() || !strings.Contains(c.systemPrompt(), "$MANAGER_TRANSCRIPT") {
			t.Fatal("missing editor", protocol)
		}
		c.Boundaries.AllowCompact = false
		if c.canEditTranscript() || strings.Contains(c.systemPrompt(), "$MANAGER_TRANSCRIPT") {
			t.Fatal("ungranted editor", protocol)
		}
	}
	c.engine.protocol = "openai-chat"
	c.Boundaries.AllowCompact = true
	if err := os.WriteFile(filepath.Join(dir, "context.txt"), []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	ran := 0
	c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
		ran++
		if ctx.Value(noTranscriptKey{}) == nil {
			t.Error("exposed unavailable path")
		}
		return "exit=0\nok", nil
	}}
	if _, err := c.submitEngine(t.Context(), "task"); err != nil || ran != 1 || calls.Load() != 2 {
		t.Fatal(err, ran, calls.Load())
	}
}
