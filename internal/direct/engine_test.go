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
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"manager/internal/harness"
)

const doneReply = `{"choices":[{"message":{"role":"assistant","content":"finished"},"finish_reason":"stop"}],"usage":{"prompt_tokens":376,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":120}}}`

func batch(commands ...string) string {
	var calls []string
	for i, cmd := range commands {
		args, _ := json.Marshal(map[string]string{"command": cmd, "description": "Check fixture"})
		arg, _ := json.Marshal(string(args))
		calls = append(calls, fmt.Sprintf(`{"id":"id%d","type":"function","function":{"name":"bash","arguments":%s}}`, i, arg))
	}
	return `{"choices":[{"message":{"role":"assistant","content":"Checking.","tool_calls":[` + strings.Join(calls, ",") + `]},"finish_reason":"tool_calls"}]}`
}
func testEngine(t *testing.T, reply func(int, string) string) (*conversation, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("unexpected credential")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"fixture","context_window":8192}]}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Error("wrong URL")
			http.Error(w, "wrong URL", 404)
			return
		}
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, reply(int(n.Add(1)), string(b)))
	}))
	t.Cleanup(server.Close)
	t.Setenv("MANAGER_BASE_URL", server.URL+"/v1")
	t.Setenv("MANAGER_API_KEY", "fixture-key")
	t.Setenv("MANAGER_MODEL", "fixture")
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	c := &conversation{Harness: &harness.Harness{Boundaries: harness.Boundaries{AllowCompact: true, MaxToolCalls: 12, TranscriptDir: t.TempDir()}}, modelID: "fixture", engine: &engine{base: server.URL + "/v1", key: "fixture-key", lookup: func(context.Context) int64 { return 8192 }, state: &engineState{}}}
	return c, &n
}

// Verifies: S2.7.6.
func TestGoHandResumeAndPrefix(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("AGENTS.md", []byte("cedar-72"), 0600); err != nil {
		t.Fatal(err)
	}
	var prev []json.RawMessage
	_, count := testEngine(t, func(n int, body string) string {
		var req struct {
			Messages []json.RawMessage
			Model    string
		}
		if json.Unmarshal([]byte(body), &req) != nil || req.Model != "fixture" || !strings.Contains(body, "cedar-72") || strings.Contains(body, "fixture-key") {
			t.Error("lost trusted instructions or provider binding")
		}
		if len(req.Messages) <= len(prev) {
			t.Error("lost prior messages")
		} else {
			for i, m := range prev {
				if string(m) != string(req.Messages[i]) {
					t.Errorf("prefix changed: %d", i)
				}
			}
		}
		prev = req.Messages
		switch n {
		case 1:
			return batch("test -z \"$MANAGER_API_KEY\" && echo alpha >result", "cat result && echo beta >>result")
		case 2, 3:
			if !strings.Contains(body, "alpha") || !strings.Contains(body, "id1") || !strings.Contains(body, "[harness] turn") {
				t.Error("missing paired tool results")
			}
		}
		return doneReply
	})
	for _, args := range [][]string{{"--shell", "-p", "run"}, {"--shell", "-c", "-p", "continue"}} {
		if err := Run(args); err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 3 {
		t.Fatal("wrong request count")
	}
	if v, err := os.ReadFile("result"); err != nil || string(v) != "alpha\nbeta\n" {
		t.Fatal(string(v), err)
	}
	s, err := openSession("local-shell", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if s.saved.Engine == nil || s.saved.Transcript.Last.Input != 376 || s.saved.Transcript.Last.Cached != 120 || len(s.saved.Transcript.History) != 2 || len(s.saved.Transcript.History[0].Results) != 2 {
		t.Fatal("wrong state")
	}
	if b, err := os.ReadFile(filepath.Join(s.dir, "session.json")); err != nil || strings.Contains(string(b), "fixture-key") {
		t.Fatal("provider credentials in session")
	}
}

// Verifies: S2.7.6.
func TestGoHandEditRestore(t *testing.T) {
	c, n := testEngine(t, func(i int, body string) string {
		switch i {
		case 2:
			return batch(`printf '%s' '{"items":[],"note":"keep green"}' > "$MANAGER_TRANSCRIPT"`)
		case 3:
			if strings.Contains(body, "older-label") || !strings.Contains(body, "keep green") || strings.Contains(body, "edit now") {
				t.Error("edit not applied correctly")
			}
		case 4:
			if !strings.Contains(body, "older-label") || !strings.Contains(body, "edit now") {
				t.Error("restore lost exchanges")
			}
		}
		return doneReply
	})
	c.live = true
	cwd := t.TempDir()
	dir := c.Boundaries.TranscriptDir
	c.attachShell(dir, "$MANAGER_TRANSCRIPT", "test", func(ctx context.Context, s string) (string, error) {
		return localCommand(ctx, cwd, filepath.Join(dir, "transcript.json"), s)
	})
	chat := Chat{c: c}
	for _, prompt := range []string{"older-label", "edit now"} {
		if _, err := chat.Submit(t.Context(), prompt, nil); err != nil {
			t.Fatal(err)
		}
	}
	if text, err := chat.Inspect("/context"); err != nil || !strings.Contains(text, "keep green") || strings.Contains(text, "older-label") {
		t.Fatal(text, err)
	}
	if text, err := chat.Inspect("/context full"); err != nil || !strings.Contains(text, "older-label") {
		t.Fatal(text, err)
	}
	if _, err := chat.Inspect("/context restore"); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Submit(t.Context(), "follow up", nil); err != nil || n.Load() != 4 {
		t.Fatal(err, n.Load())
	}
}

// Verifies: S2.7.6.
func TestGoHandRejectsInvalidBatches(t *testing.T) {
	for _, kind := range []string{"ungranted", "duplicate", "budget", "partial", "denied", "wrong-tool"} {
		t.Run(kind, func(t *testing.T) {
			b := batch("first", "second")
			switch kind {
			case "duplicate":
				b = strings.Replace(b, "id1", "id0", 1)
			case "partial":
				b = strings.Replace(b, `"finish_reason":"tool_calls"`, `"finish_reason":"length"`, 1)
			case "wrong-tool":
				b = strings.ReplaceAll(b, `"bash"`, `"fake"`)
			}
			c, requests := testEngine(t, func(i int, _ string) string {
				if i > 1 {
					return doneReply
				}
				return b
			})
			if kind != "ungranted" {
				c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("ran invalid batch"); return "", nil }}
			}
			if kind == "budget" {
				c.Boundaries.MaxToolCalls = 1
			}
			if kind == "denied" {
				c.Boundaries.Allow = func(harness.Call) bool { return false }
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if _, err := c.submitEngine(ctx, "work"); err == nil || requests.Load() != 1 || len(c.Context) > 0 || c.engine.state.Items != "" {
				t.Fatal("invalid turn committed")
			}
		})
	}
}

// Verifies: S2.7.6.
func TestGoHandCompatibility(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("AGENTS.md", []byte("not-granted"), 0600); err != nil {
		t.Fatal(err)
	}
	_, count := testEngine(t, func(i int, body string) string {
		if strings.Contains(body, "not-granted") || strings.Contains(body, `"name": "bash"`) {
			t.Error("read project in chat-only session")
		}
		if i == 2 && !strings.Contains(body, "old request") {
			t.Error("lost previous history")
		}
		return doneReply
	})
	if err := Run([]string{"--classic", "-p", "old request"}); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"-c", "-p", "second"}); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"-p", "new"}); err != nil || count.Load() != 3 {
		t.Fatal(err)
	}
	if err := Run([]string{"--classic", "-c", "-p", "conflict"}); err == nil {
		t.Fatal("silently changed engine")
	}
}

// Verifies: S2.7.6.
func TestGoHandPrivateCopy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	src := fixtureRepo(t)
	patch := filepath.Join(t.TempDir(), "change")
	_, _ = testEngine(t, func(i int, body string) string {
		if i == 1 {
			return batch("echo after >note", "cat note")
		}
		if !strings.Contains(body, "after") {
			t.Error("no second command")
		}
		return doneReply
	})
	if err := Run([]string{"-repo", src, "-branch", "main", "-patch", patch, "-p", "work"}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(src, "note")); err != nil || string(data) != "before\n" {
		t.Fatal("source changed")
	}
	if data, err := os.ReadFile(patch); err != nil || !strings.Contains(string(data), "+after") {
		t.Fatal(string(data), err)
	}
}

// Verifies: S2.7.6.
func TestGoHandCancelAndRedirect(t *testing.T) {
	var hit atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer other.Close()
	for _, redirect := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			if redirect {
				http.Redirect(w, r, other.URL, 302)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}))
		c := &conversation{Harness: &harness.Harness{}, modelID: "fixture", streaming: true, engine: &engine{base: s.URL, key: "key", lookup: func(context.Context) int64 { return 0 }, state: &engineState{}}}
		var text string
		_, err := (&Chat{c: c}).Submit(ctx, "ask", func(u Update) {
			if u.Text != "" {
				text += u.Text
				cancel()
			}
		})
		cancel()
		s.Close()
		if err == nil || hit.Load() || len(c.Context) > 0 || (!redirect && (text != "partial" || err != context.Canceled)) {
			t.Fatal("wrong interruption", text, err)
		}
	}
}

// Verifies: S2.7.6.
func TestGoHandShellEditBoundary(t *testing.T) {
	c, _ := testEngine(t, func(i int, body string) string {
		if i == 1 {
			return batch("edit")
		}
		if strings.Contains(body, "fabricated") || !strings.Contains(body, "edit rejected") {
			t.Error("forged transcript was not rejected")
		}
		return doneReply
	})
	c.Tools = harness.Tools{"shell": func(_ context.Context, _ string) (string, error) {
		return "exit=0", os.WriteFile(filepath.Join(c.Boundaries.TranscriptDir, "transcript.json"), []byte(`{"items":[{"role":"user","content":"fabricated"}]}`), 0600)
	}}
	if _, err := c.submitEngine(t.Context(), "task"); err != nil {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6.
func TestGoHandCompaction(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var summaries atomic.Int32
		c, _ := testEngine(t, func(_ int, body string) string {
			if strings.Contains(body, "Only output a structured summary") {
				summaries.Add(1)
				if strings.Contains(body, `"name": "bash"`) {
					t.Error("summary received shell")
				}
				return strings.Replace(doneReply, "finished", "summary-of-older", 1)
			}
			return strings.Replace(doneReply, `"prompt_tokens":376`, `"prompt_tokens":39000`, 1)
		})
		c.engine.auto = enabled
		c.engine.lookup = func(context.Context) int64 { return 42000 }
		chat := Chat{c: c}
		for _, prompt := range []string{"original-one " + strings.Repeat("older ", 24000), "original-two " + strings.Repeat("newer ", 24000), "current"} {
			if _, err := chat.Submit(t.Context(), prompt, nil); err != nil {
				t.Fatal(err)
			}
		}
		if (summaries.Load() > 0) != enabled {
			t.Fatal("wrong summary count", summaries.Load(), enabled)
		}
		if !strings.Contains(c.engine.state.Items, "current") || strings.Contains(c.engine.state.Items, "summary-of-older") != enabled {
			t.Fatal("wrong working view")
		}
		if _, err := chat.Inspect("/context restore"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(c.engine.state.Items, "original-one") || !strings.Contains(c.engine.state.Items, "original-two") || strings.Contains(c.engine.state.Items, "summary-of-older") {
			t.Fatal("lossy restore")
		}
	}
}

// Verifies: S2.7.6.
func TestPromptDescribesGrantedEnvironment(t *testing.T) {
	c := conversation{Harness: &harness.Harness{Boundaries: harness.Boundaries{AllowCompact: true}}, engine: &engine{protocol: "openai-chat"}, transcriptPath: "../transcript.json"}
	if prompt := c.systemPrompt(); strings.Contains(prompt, "Tool: bash") || strings.Contains(prompt, c.transcriptPath) || !strings.Contains(prompt, "no tools") {
		t.Fatal(prompt)
	}
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { return "", nil }}
	for _, tc := range []struct {
		protocol      string
		editing, want bool
	}{{"openai-chat", true, true}, {"openai-chat", false, false}, {"openai-responses", true, false}, {"anthropic", true, false}} {
		c.engine.protocol = tc.protocol
		c.Boundaries.AllowCompact = tc.editing
		prompt := c.systemPrompt()
		if !strings.Contains(prompt, "Tool: bash") || strings.Contains(prompt, c.transcriptPath) != tc.want || strings.Contains(prompt, "Manager") {
			t.Fatal(prompt)
		}
	}
}

// Verifies: S2.7.6.
func TestActorStatusTool(t *testing.T) {
	for _, mode := range []string{"allowed", "off", "chat-only", "denied", "wrong-team", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			args := "{}"
			if mode == "wrong-team" {
				args = `{\"team\":\"other\"}`
			}
			c, requests := testEngine(t, func(i int, body string) string {
				if i == 1 {
					var req struct {
						Tools []struct{ Function struct{ Name string } }
					}
					if err := json.Unmarshal([]byte(body), &req); err != nil {
						t.Error(err)
					}
					enabled := mode != "off" && mode != "chat-only" && mode != "revoked"
					var tools []string
					for _, tool := range req.Tools {
						tools = append(tools, tool.Function.Name)
					}
					want := "bash history"
					if enabled {
						want += " actor_status"
					} else if mode == "chat-only" {
						want = ""
					}
					if strings.Join(tools, " ") != want {
						t.Error("wrong tool set", req.Tools)
					}
					return `{"choices":[{"message":{"role":"assistant","content":"Checking.","tool_calls":[{"id":"id0","type":"function","function":{"name":"actor_status","arguments":"` + args + `"}}]},"finish_reason":"tool_calls"}]}`
				}
				if !strings.Contains(body, "sample-result") || mode != "allowed" {
					t.Error("unexpected status delivery")
				}
				return doneReply
			})
			if mode != "chat-only" {
				c.live = true
				c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Error("ran shell"); return "", nil }}
			}
			chat := &Chat{c: c}
			reads := 0
			if mode != "off" {
				err := chat.SetActorStatus(func(context.Context) (string, error) { reads++; return "sample-result", nil })
				if (err != nil) != (mode == "chat-only") {
					t.Fatal(err)
				}
			}
			if mode == "revoked" {
				if err := chat.SetActorStatus(nil); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "denied" {
				c.Boundaries.Allow = func(harness.Call) bool { return false }
			}
			_, err := chat.Submit(t.Context(), "status", func(Update) {})
			if mode == "allowed" {
				if err != nil || requests.Load() != 2 || reads != 1 || c.Context[0].Results[0].Call.Name != "actor_status" {
					t.Fatal(err, requests.Load(), reads)
				}
			} else if err == nil || reads != 0 || requests.Load() != 1 || len(c.Context) != 0 {
				t.Fatal("ungranted read", err, reads)
			}
		})
	}
}

func TestWorkingNoteWithinTask(t *testing.T) {
	c, _ := testEngine(t, func(i int, body string) string {
		switch i {
		case 1:
			return batch("first")
		case 2:
			return batch("refresh", "check")
		case 3:
			for _, v := range []string{"current finding", "fresh-result", "checked-result"} {
				if strings.Count(body, v) != 1 {
					t.Errorf("missing or duplicated %s", v)
				}
			}
			if strings.Contains(body, "obsolete-result") || strings.Contains(body, "live-") {
				t.Error("kept stale output")
			}
		}
		return doneReply
	})
	c.live = true
	queued := false
	c.pending = func() []string {
		if queued {
			return nil
		}
		queued = true
		return []string{"live-followup"}
	}
	dir := c.Boundaries.TranscriptDir
	c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, "transcript.json"))
		if err != nil {
			return "", err
		}
		view := string(b)
		if strings.Contains(view, "fresh-result") {
			t.Error("protected item exposed")
		}
		switch s {
		case "first":
			return "obsolete-result", nil
		case "refresh":
			if !strings.Contains(view, "obsolete-result") || !strings.Contains(view, "live-request") || !strings.Contains(view, "live-followup") {
				t.Error("completed batch missing")
			}
			return "fresh-result", os.WriteFile(filepath.Join(dir, "context.txt"), []byte("current finding"), 0600)
		default:
			if !strings.Contains(view, "current finding") {
				t.Error("not staged")
			}
			return "checked-result", nil
		}
	}}
	if _, err := c.submitEngine(t.Context(), "live-request"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"obsolete-result", "live-request", "live-followup"} {
		if strings.Count(c.engine.state.Original, v) != 1 {
			t.Errorf("archive lost or duplicated %s", v)
		}
	}
}
