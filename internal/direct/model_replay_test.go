package direct

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

// Real subprocess and HTTP serialization with fixture identities only.
func TestModelProviderRoundTrip(t *testing.T) {
	for _, edited := range []bool{false, true} {
		t.Run(fmt.Sprint(edited), func(t *testing.T) {
			home := fakeClaude(t)
			claudeStatus(t, home, validClaude)
			_, login := runnerFixture(t)
			account := login("local-fixture")
			sourcePlan := source("chatgpt", chatGPTBase, account)
			target, err := (ModelSource{protocol: claudeProtocol}).Pin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			o := options{protocol: "chatgpt", compact: true}
			old, err := openSession(o.scope(), "", "", false)
			if err != nil {
				t.Fatal(err)
			}
			x := harness.Exchange{Prompt: "initial request", Answer: "prior answer", Results: []harness.Result{{Call: harness.Call{ID: "a", Name: "shell", Input: "echo goal"}, Output: "known result"}}}
			h := &harness.Harness{Context: harness.Context{x, {BoardEvent: true, Prompt: "[Board] need board-private", Answer: "board-response"}}}
			state := &engineState{Desk: "desk-only"}
			state.Items = `[{"type":"reasoning","encrypted_content":"opaque-state"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"short version"}]},{"type":"function_call","name":"bash","call_id":"native-id","arguments":"echo goal"},{"type":"function_call_output","call_id":"native-id","output":"known result"}]`
			if edited {
				state.Original = `[{"type":"message","role":"user","content":"initial request"}]`
			}
			state.Meta = `{"session_id":"provider-private"}`
			c := &conversation{session: old, Harness: h, interactive: true, modelID: planModel, engine: &engine{protocol: "chatgpt", base: chatGPTBase, key: account, state: state}}
			defer func() { c.session.close() }()
			c.configureSwitch(o, o.bindingBase(chatGPTBase), account)
			if err := old.bind(h, c.bindingBase, account, planModel); err != nil {
				t.Fatal(err)
			}
			old.saved.Engine = state
			if err := old.save(h); err != nil {
				t.Fatal(err)
			}
			chat := &Chat{c: c, ID: old.id, Model: planModel}
			chat.describeRunner()
			check := func(body string) {
				t.Helper()
				for _, bad := range []string{"opaque-state", "native-id", "provider-private", "board-private", "board-response", "desk-only", "plan-secret", "private-refresh"} {
					if strings.Contains(body, bad) {
						t.Errorf("leaked %q", bad)
					}
				}
				for _, want := range []string{"known result", "echo goal"} {
					if strings.Count(body, want) != 1 {
						t.Errorf("missing or repeated %q", want)
					}
				}
				if strings.Contains(body, "initial request") == edited || strings.Contains(body, "prior answer") == edited || strings.Contains(body, "short version") != edited {
					t.Error("wrong working history")
				}
			}
			if err := chat.SelectModel(target, "sonnet", false); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(home + "/submitted"); !os.IsNotExist(err) {
				t.Fatal("automatic request")
			}
			if chat.ID == old.id || len(chat.History()) != 1 || chat.History()[0].Prompt != x.Prompt || c.engine.state.Desk != "desk-only" {
				t.Fatal("lost copied chat")
			}
			// Reopen the target checkpoint before its first turn.
			id := c.session.id
			c.session.close()
			s, err := openSession(c.launch.scope(), "", id, false)
			if err != nil {
				t.Fatal(err)
			}
			c.session = s
			if err = s.bind(h, c.bindingBase, c.engine.key, chat.Model); err != nil {
				t.Fatal(err)
			}
			c.engine.state = s.saved.Engine
			if _, err := chat.Submit(t.Context(), "continued in Claude", nil); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(home + "/submitted")
			if err != nil {
				t.Fatal(err)
			}
			check(string(data))
			if err := chat.SelectModel(sourcePlan, planModel, false); err != nil {
				t.Fatal(err)
			}
			if len(chat.History()) != 2 || c.engine.state.Desk != "desk-only" || c.engine.state.Meta == state.Meta {
				t.Fatal("bad destination state")
			}
			check(c.engine.state.Items)
			// Replace only the endpoint and auth transport with a local Responses server.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					io.WriteString(w, `{"data":[]}`)
					return
				}
				data, _ := io.ReadAll(r.Body)
				check(string(data))
				var req struct {
					Input []struct {
						Type, Role string
						Content    json.RawMessage
					}
				}
				if json.Unmarshal(data, &req) != nil || len(req.Input) < 3 {
					t.Error("missing input")
				}
				for _, m := range req.Input {
					if m.Type == "function_call" || m.Type == "function_call_output" {
						t.Error("inherited tool calls")
					}
				}
				for _, want := range []string{"continued in Claude", "example", "back on Responses"} {
					if strings.Count(string(data), want) != 1 {
						t.Errorf("missing %q", want)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"resp-1","status":"completed","model":"fixture","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"finished"}]}],"usage":{"input_tokens":20,"output_tokens":2}}`)
			}))
			defer srv.Close()
			e := *c.engine
			e.protocol = "openai-responses"
			e.base = srv.URL + "/v1"
			e.key = "fixture"
			e.lookup = nil
			e.lookup, _, err = (options{protocol: e.protocol}).modelWindow(e.base, e.key, chat.Model)
			if err != nil {
				t.Fatal(err)
			}
			c.engine = &e
			if _, err := chat.Submit(t.Context(), "back on Responses", nil); err != nil {
				t.Fatal(err)
			}
			if _, err := chat.Inspect("/context restore"); err != nil {
				t.Fatal(err)
			}
			restored := c.Transcript()
			if _, err := c.transferReplay(&restored, claudeProtocol); err != nil || restored.Note != "" || restored.Hidden != 0 || len(restored.History) != 3 {
				t.Fatal("stale edit returned after restore", err)
			}
			if !strings.Contains(e.state.Items, "initial request") || !strings.Contains(e.state.Items, "finished") || strings.Contains(e.state.Items, "board-private") {
				t.Fatal("lost original exchanges")
			}
		})
	}
}

// Importing a large native edit must not require the receiving agent to
// rewrite the note just to remove an unrelated exchange.
func TestImportedReplayCanBeEdited(t *testing.T) {
	dir := t.TempDir()
	original := harness.Exchange{Prompt: "private initial", Answer: "original result"}
	c := &conversation{Harness: &harness.Harness{Context: harness.Context{original}}, engine: &engine{protocol: "chatgpt", state: new(engineState)}}
	state := c.engine.state
	state.Items = `[{"role":"assistant","content":"` + strings.Repeat("w", 70000) + `"}]`
	state.Original = `[{"role":"user","content":"private initial"}]`
	transcript := c.Transcript()
	if _, err := c.transferReplay(&transcript, claudeProtocol); err != nil {
		t.Fatal(err)
	}
	transcript.History = append(transcript.History, harness.Exchange{Prompt: "next", Answer: "done"})
	if err := c.Resume(transcript); err != nil {
		t.Fatal(err)
	}
	view := c.View()
	if len(view.Context) != 1 || len(view.Note) < 65536 {
		t.Fatal("wrong imported replay")
	}
	edit := func(note string, want bool) {
		t.Helper()
		out, changed, err := harness.EditView(dir, &view, func() (string, error) {
			raw, _ := json.Marshal(map[string]any{"items": harness.Context{}, "note": note})
			return "exit=0\n", os.WriteFile(filepath.Join(dir, "transcript.json"), raw, 0600)
		})
		if err != nil || changed != want {
			t.Fatal(out, err)
		}
	}
	edit(view.Note+"extra", false)
	edit(view.Note, true)
	edit("shorter for next turn", true)
	if len(view.Context) != 0 || view.Note != "shorter for next turn" || c.Context[0].Prompt != original.Prompt {
		t.Fatal("edited the archive")
	}
	state.Items = `[{"role":"assistant","content":"` + strings.Repeat("z", 8<<20) + `"}]`
	if _, err := c.transferReplay(&transcript, claudeProtocol); err == nil {
		t.Fatal("oversized replay silently transferred")
	}
}
