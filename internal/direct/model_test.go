package direct

import (
	"encoding/json"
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

// Verifies: S2.7.6.
func TestSwitchHarnessModel(t *testing.T) {
	t.Chdir(t.TempDir())
	const target = "gpt-6.3-astra"
	c, calls := testEngine(t, func(i int, body string) string {
		var req struct{ Model string }
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Error(err)
		}
		if i == 1 && req.Model != "fixture" || i == 2 && (req.Model != target || strings.Contains(body, "private-old") || !strings.Contains(body, "new-guidance")) {
			t.Errorf("wrong model or history in request %d", i)
		}
		return doneReply
	})
	o := options{protocol: "openai-chat", shell: true}
	e := c.engine
	c.live, c.cwd = true, "."
	c.undo = &undoLog{}
	c.configureSwitch(o, e.base, e.key)
	s, err := openSession(o.scope(), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c.session = s
	defer func() { c.session.close() }()
	if err := s.bind(c.Harness, e.base, e.key, c.modelID); err != nil {
		t.Fatal(err)
	}
	s.saved.Engine = e.state
	chat := &Chat{c: c, Model: c.modelID, ID: s.id}
	if _, err := chat.Submit(t.Context(), "private-old", nil); err != nil {
		t.Fatal(err)
	}
	oldUndo := c.undo
	if err := os.WriteFile("AGENTS.md", []byte("new-guidance"), 0600); err != nil {
		t.Fatal(err)
	}
	if question, err := chat.ModelChangePrompt(target); err != nil || !strings.Contains(question, "live Bash") {
		t.Fatal(question, err)
	}
	if chat.ChangeModel(target, false) == nil || chat.ChangeModel("bad\nname", true) == nil {
		t.Fatal("missing consent or validation")
	}
	chat.Queue("old model only")
	if chat.ChangeModel(target, true) == nil || chat.Next() != "old model only" {
		t.Fatal("queue crossed model")
	}
	if chat.ID != s.id || len(chat.History()) != 1 || chat.Meter().Window != 8192 {
		t.Fatal("changed before confirmation")
	}
	if err := chat.ChangeModel(target, true); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || chat.Model != target || chat.ID == s.id || len(chat.History()) != 0 || chat.Meter().Input != 0 || oldUndo == c.undo || e.state.Items != "" {
		t.Fatal("stale model state or automatic request")
	}
	if _, err := chat.Submit(t.Context(), "new prompt", nil); err != nil {
		t.Fatal(err)
	}
	if chat.Meter().Window != 0 || calls.Load() != 2 {
		t.Fatal("stale window or fallback")
	}
	if err := chat.Switch(s.id, false); err == nil {
		t.Fatal("opened another model's history")
	}
	old, err := openSession(o.scope(), "", s.id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer old.close()
	var h harness.Harness
	if err := old.bind(&h, e.base, e.key, "fixture"); err != nil || len(h.Context) != 1 || h.Context[0].Prompt != "private-old" {
		t.Fatal("old session changed", err)
	}
	if err := chat.Switch("", true); err != nil || c.session.saved.Model != target || len(chat.History()) != 1 {
		t.Fatal("fork lost new binding", err)
	}
}

// Verifies: S2.7.6.
func TestModelNotFoundKeepsGatewayChoice(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{"data":[{"id":"old"}]}`)
			return
		}
		var req struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		switch calls.Add(1) {
		case 1:
			if req.Model != "gpt-6.3-astra" {
				t.Error(req.Model)
			}
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"code":"model_not_found","message":"private body"}}`)
		case 2:
			if req.Model != "Case/Sensitive" {
				t.Error(req.Model)
			}
			io.WriteString(w, doneReply)
		default:
			t.Error("unexpected fallback")
		}
	}))
	defer server.Close()
	p, err := loadPreferences(true)
	if err != nil {
		t.Fatal(err)
	}
	p.Model, p.Gateway, p.Trust = "old", "bound", "old-only"
	if err := p.save(); err != nil {
		t.Fatal(err)
	}
	c := &conversation{Harness: &harness.Harness{}, modelID: p.Model, gateway: &p, engine: &engine{base: server.URL + "/v1", key: "fixture", protocol: "openai-chat"}}
	c.configureSwitch(options{protocol: "openai-chat"}, c.engine.base, c.engine.key)
	chat := &Chat{c: c, Model: p.Model}
	if err := chat.ChangeModel("gpt-6.3-astra", false); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Submit(t.Context(), "hi", nil); err == nil || !strings.Contains(err.Error(), "model not found") || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	if cur, err := loadPreferences(false); err != nil || cur.Model != "old" || calls.Load() != 1 || len(chat.History()) != 0 {
		t.Fatal("replaced default after rejection", err)
	}
	if err := chat.ChangeModel("Case/Sensitive", false); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Submit(t.Context(), "test", nil); err != nil {
		t.Fatal(err)
	}
	if cur, err := loadPreferences(false); err != nil || cur.Model != "Case/Sensitive" || cur.Trust != "old-only" || calls.Load() != 2 {
		t.Fatal("did not update model independently of trust", err)
	}
}
