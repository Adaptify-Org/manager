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

func historyCall(raw string) string {
	args, _ := json.Marshal(raw)
	return fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"lookup","type":"function","function":{"name":"history","arguments":%s}}]},"finish_reason":"tool_calls"}]}`, args)
}
func TestHistoryAcrossRestart(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.WriteFile("orientation-only", []byte("unread-content"), 0600); err != nil {
		t.Fatal(err)
	}
	_, n := testEngine(t, func(i int, body string) string {
		var req struct {
			Messages []struct {
				Role    string
				Content string
			}
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Error(err)
			return doneReply
		}
		var last string
		for _, m := range req.Messages {
			if m.Role == "tool" {
				last = m.Content
			}
		}
		switch i {
		case 1:
			if !strings.Contains(body, "orientation-only") || strings.Contains(body, "unread-content") || !strings.Contains(body, "on_PATH") || !strings.Contains(body, `"history"`) {
				t.Error("missing startup or tool info, or read file contents")
			}
			return batch(`printf 'first finding' > "$MANAGER_NOTE"`)
		case 2:
			if !strings.Contains(body, "history ref r1") || strings.Contains(body, "old-objective") || strings.Contains(body, "orientation-only") {
				t.Error("first rewrite not applied")
			}
			return doneReply
		case 3:
			if strings.Contains(body, "orientation-only") {
				t.Error("repeated workspace on resume")
			}
			return batch(`printf 'current objective' > "$MANAGER_NOTE"`)
		case 4:
			return historyCall(`{"ref":"r2"}`)
		case 5:
			if !strings.Contains(last, `"r1.1"`) || !strings.Contains(last, "current objective") || strings.Contains(last, "old-objective") {
				t.Errorf("bad revision chain: %s", last)
			}
			return historyCall(`{"ref":"r1"}`)
		case 6:
			if !strings.Contains(last, `"m2"`) || !strings.Contains(last, "first finding") {
				t.Errorf("missing sources: %s", last)
			}
			return historyCall(`{"ref":"m2"}`)
		case 7:
			if !strings.Contains(last, "old-objective") || strings.Contains(last, "fixture-key") {
				t.Error("missing original or leaked connection")
			}
			return historyCall(`{"query":"new-direction"}`)
		case 8:
			if !strings.Contains(last, "new-direction") {
				t.Error("missing search result")
			}
			return historyCall(`{}`)
		case 9:
			if !strings.Contains(last, "2 revisions") {
				t.Error(last)
			}
		}
		return doneReply
	})
	for _, args := range [][]string{{"--shell", "-p", "old-objective"}, {"--shell", "-c", "-p", "new-direction"}} {
		if err := Run(args); err != nil {
			t.Fatal(err)
		}
	}
	if n.Load() != 9 {
		t.Fatal(n.Load())
	}
}
func TestHistoryGrant(t *testing.T) {
	for _, tc := range []struct {
		name          string
		live, enabled bool
	}{{"isolated", false, true}, {"disabled", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			c, n := testEngine(t, func(i int, b string) string {
				if strings.Contains(b, `"history"`) {
					t.Error("wrong tool grant")
				}
				return historyCall(`{}`)
			})
			c.live = tc.live
			c.Boundaries.AllowCompact = tc.enabled
			c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("history used shell"); return "", nil }}
			if _, err := c.submitEngine(t.Context(), "task"); err == nil || !strings.Contains(err.Error(), "history is not enabled") || len(c.Context) > 0 || n.Load() != 1 {
				t.Fatal("ungranted lookup not rejected", err)
			}
		})
	}
}

func TestHistoryOptionalSelectors(t *testing.T) {
	for _, raw := range []string{`{"query":"","ref":"m1","offset":0}`, `{"query":"original","ref":"","offset":null}`, `{"query":null,"ref":null,"offset":0}`} {
		t.Run(raw, func(t *testing.T) {
			c, n := testEngine(t, func(i int, body string) string {
				if i == 1 {
					return historyCall(raw)
				}
				return doneReply
			})
			c.live = true
			c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("unexpected shell"); return "", nil }}
			if _, err := c.submitEngine(t.Context(), "original prompt"); err != nil {
				t.Fatal(err)
			}
			if n.Load() != 2 || len(c.Context) != 1 || len(c.Context[0].Results) != 1 || !strings.Contains(c.Context[0].Results[0].Output, "original") {
				t.Fatalf("history lookup failed: %+v", c.Context)
			}
		})
	}
}

func TestHistoryCorrection(t *testing.T) {
	for _, raw := range []string{`{"path":"/tmp"}`, `{"offset":-1}`, `{"ref":"r1","query":"task"}`, `{"query":42}`} {
		t.Run(raw, func(t *testing.T) {
			c, n := testEngine(t, func(i int, body string) string {
				switch i {
				case 1:
					// A bad lookup rejects even an earlier, otherwise valid, shell call.
					_, tail, _ := strings.Cut(historyCall(raw), `"tool_calls":[`)
					lookup, _, _ := strings.Cut(tail, `]},"finish_reason"`)
					return strings.Replace(batch("never run"), `]},"finish_reason"`, `,`+lookup+`]},"finish_reason"`, 1)
				case 2:
					if strings.Count(body, "Batch not run: invalid history arguments") != 2 {
						t.Error("missing paired correction results")
					}
					return historyCall(`{"ref":"m1"}`)
				default:
					return doneReply
				}
			})
			c.live = true
			c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("rejected batch ran shell"); return "", nil }}
			if _, err := c.submitEngine(t.Context(), "task"); err != nil {
				t.Fatal(err)
			}
			if n.Load() != 3 || len(c.Context) != 1 || len(c.Context[0].Results) != 1 || c.Context[0].Results[0].Call.Input != `{"ref":"m1"}` {
				t.Fatalf("unexpected calls: %+v", c.Context)
			}
		})
	}
}

func TestHistoryRepeatedInvalidIsBounded(t *testing.T) {
	c, n := testEngine(t, func(i int, body string) string { return historyCall(`{"offset":-1}`) })
	c.live = true
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("unexpected shell"); return "", nil }}
	if _, err := c.submitEngine(t.Context(), "task"); err == nil || !strings.Contains(err.Error(), "repeatedly") || n.Load() != 3 || len(c.Context) != 0 {
		t.Fatal(n.Load(), err)
	}
}

func TestEditRollbackKeepsExecutedBatch(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, batch("rewrite"))
		case 2:
			if !strings.Contains(string(b), "unaccepted-revision") {
				t.Error("no proposal")
			}
			http.Error(w, `{"error":{"message":"invalid messages"}}`, 400)
		default:
			for _, s := range []string{"original-goal", "already-ran", "new-followup"} {
				if strings.Count(string(b), s) != 1 {
					t.Errorf("rollback lost or duplicated %s", s)
				}
			}
			if strings.Contains(string(b), "unaccepted-revision") {
				t.Error("rejected edit kept")
			}
			io.WriteString(w, doneReply)
		}
	}))
	defer server.Close()
	c, _ := testEngine(t, func(int, string) string { return doneReply })
	c.engine.base = server.URL + "/v1"
	c.live = true
	ran := 0
	queued := false
	c.pending = func() []string {
		if queued {
			return nil
		}
		queued = true
		return []string{"new-followup"}
	}
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) {
		ran++
		return "already-ran", os.WriteFile(filepath.Join(c.Boundaries.TranscriptDir, "context.txt"), []byte("unaccepted-revision"), 0600)
	}}
	if _, err := c.submitEngine(t.Context(), "original-goal"); err != nil || ran != 1 || calls.Load() != 3 || strings.Contains(c.engine.state.Meta, "unaccepted-revision") {
		t.Fatal(err, ran, calls.Load())
	}
}
func TestOrientationBounded(t *testing.T) {
	cwd := t.TempDir()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "rg"), []byte("#!/bin/sh\ntouch sentinel"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 160 {
		if err := os.WriteFile(filepath.Join(cwd, fmt.Sprintf("name-%03d\n<file>", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	text := orientation(cwd)
	if !strings.Contains(text, `"partial_listing":true`) || !strings.Contains(text, `"on_PATH":["rg"]`) || len(text) > 1200 || strings.ContainsAny(text, "\n<") {
		t.Fatal(text)
	}
	t.Setenv("HOME", cwd)
	if strings.Contains(orientation(cwd), "name-") {
		t.Error("listed home")
	}
}

func TestAutoCompactHistory(t *testing.T) {
	var read atomic.Bool
	c, _ := testEngine(t, func(_ int, body string) string {
		if strings.Contains(body, "Only output a structured summary") {
			return strings.Replace(doneReply, "finished", "compressed finding", 1)
		}
		if strings.Contains(body, "compressed finding") && !read.Swap(true) {
			return historyCall(`{"ref":"r1"}`)
		}
		return strings.Replace(doneReply, `"prompt_tokens":376`, `"prompt_tokens":39000`, 1)
	})
	c.engine.auto = true
	c.engine.lookup = func(context.Context) int64 { return 42000 }
	c.live = true
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("unexpected shell"); return "", nil }}
	for _, prompt := range []string{"first " + strings.Repeat("older ", 24000), "second " + strings.Repeat("newer ", 24000), "current"} {
		if _, err := c.submitEngine(t.Context(), prompt); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range c.Context {
		for _, r := range x.Results {
			if r.Call.Name == "history" && strings.Contains(r.Output, `"kind":"compact"`) && strings.Contains(r.Output, "compressed finding") && strings.Contains(r.Output, `"m1"`) {
				return
			}
		}
	}
	t.Fatal("automatic summary not linked")
}
