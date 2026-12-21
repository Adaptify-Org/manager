package direct

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"manager/internal/harness"
)

// Verifies: S2.7.6. A failed OAuth refresh may be wrapped in a 503 with a
// generic server_error code. Repeating the request cannot renew the grant.
func TestGatewaySignInFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{"data":[{"id":"fixture"}]}`)
			return
		}
		calls.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(503)
		io.WriteString(w, `{"error":{"message":"auth_unavailable: private-account invalid_grant","type":"server_error","code":"server_error"}}`)
	}))
	defer server.Close()
	t.Setenv("MANAGER_BASE_URL", server.URL+"/v1")
	t.Setenv("MANAGER_API_KEY", "fixture-secret")
	t.Setenv("MANAGER_MODEL", "fixture")
	err := Run([]string{"--chat-only", "-p", "test"})
	if err == nil || !strings.Contains(err.Error(), "sign in") || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "private-account") || calls.Load() != 1 {
		t.Fatalf("error: %v, attempts: %d", err, calls.Load())
	}
}

// Verifies: S2.7.6. A provider that hangs up without an HTTP status is named
// as that kind of connection failure, without its address.
func TestConnectionFailureNamesItsKind(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{"data":[{"id":"fixture"}]}`)
			return
		}
		io.Copy(io.Discard, r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer server.Close()
	t.Setenv("MANAGER_BASE_URL", server.URL+"/v1")
	t.Setenv("MANAGER_API_KEY", "fixture-secret")
	t.Setenv("MANAGER_MODEL", "fixture")
	err := Run([]string{"--chat-only", "-p", "test"})
	if err == nil || !strings.Contains(err.Error(), "provider connection failed · closed without a reply") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("error: %v", err)
	}
}

func runnerFixture(t *testing.T) (preferences, func(string) string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "home"))
	for _, k := range []string{"MANAGER_BASE_URL", "MANAGER_API_KEY", "MANAGER_MODEL", "FREEHAND_AUTH_BASE"} {
		t.Setenv(k, "")
	}
	t.Setenv("KB_OPENAI_BASE_URL", "http://127.0.0.1:1/v1")
	t.Setenv("KB_API_KEY_OPENAI", "gateway-secret")
	p, err := loadPreferences(false)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := harnessDir("chatgpt")
	if err != nil {
		t.Fatal(err)
	}
	return p, func(name string) string {
		b := fmt.Sprintf(`{"active":%q,"accounts":{%q:{"subject":%q,"client_id":"issued","issuer":"https://auth.openai.com","access_token":"plan-secret","refresh_token":"private-refresh","plan_usage":true,"expires_at":4102444800}}}`, name, name, name)
		if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
		id, err := chatGPTIdentity()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
}

// Verifies: S2.7.6.
func TestRunnerChoice(t *testing.T) {
	p, login := runnerFixture(t)
	id := login("account1")
	initial := options{protocol: "openai-chat", terminal: func(context.Context, *Chat) error { return nil }}
	var out strings.Builder
	choose := func(o *options, line string) (bool, error) {
		out.Reset()
		return o.chooseRunner(&p, strings.NewReader(line), &out)
	}
	o := initial
	if canceled, err := choose(&o, "/quit\n"); err != nil || !canceled || o.saveRunner != nil {
		t.Fatal(err)
	}
	if canceled, err := choose(&o, "1\n"); err != nil || canceled || o.planBinding != id || !strings.Contains(out.String(), "ChatGPT") || !strings.Contains(out.String(), "Local gateway") {
		t.Fatal(out.String(), err)
	}
	if err := o.saveRunner.save(p.dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.dir, "runner.json"))
	if err != nil || strings.Contains(string(data), "secret") || strings.Contains(string(data), id) {
		t.Fatal("runner persisted credentials", err)
	}
	o = initial
	o.latest = true
	if canceled, err := choose(&o, ""); err != nil || canceled || o.protocol != "chatgpt" || out.Len() > 0 {
		t.Fatal("resume lost choice", err)
	}
	o = initial
	o.providerSet = true
	if _, err := choose(&o, ""); err != nil || o.protocol != "openai-chat" {
		t.Fatal("explicit route ignored", err)
	}
	login("account2")
	o = initial
	if _, err := choose(&o, ""); err == nil {
		t.Fatal("new account inherited runner")
	}
	o = initial
	o.setup = true
	if _, err := choose(&o, "2\n"); err != nil || o.saveRunner == nil || o.protocol != "openai-chat" {
		t.Fatal(err)
	}
	if err := o.saveRunner.save(p.dir); err != nil {
		t.Fatal(err)
	}
	o = initial
	if _, err := choose(&o, ""); err != nil || out.Len() > 0 || o.protocol != "openai-chat" {
		t.Fatal("lost gateway", err)
	}
	t.Setenv("KB_API_KEY_OPENAI", "other")
	if _, err := choose(&o, ""); err == nil {
		t.Fatal("changed key inherited choice")
	}
}

// Verifies: S2.7.6.
func TestRunnerSwitch(t *testing.T) {
	p, login := runnerFixture(t)
	t.Setenv("PATH", "/usr/bin:/bin") // no host Claude executable
	account := login("account1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gateway-secret" {
			t.Error("wrong credentials")
		}
		if r.Method == "GET" {
			io.WriteString(w, `{"data":[{"id":"same"}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/chat/completions" || strings.Count(string(b), "old prompt") != 1 || !strings.Contains(string(b), "private reply") || strings.Contains(string(b), "actor_status") || strings.Contains(string(b), "plan-secret") || strings.Contains(string(b), "reasoning_effort") {
			t.Error("missing history or inherited connection settings or access")
		}
		calls.Add(1)
		io.WriteString(w, doneReply)
	}))
	defer server.Close()
	t.Setenv("KB_OPENAI_BASE_URL", server.URL+"/v1")
	o := options{protocol: "chatgpt", effort: "high", shell: true, compact: true, stream: true}
	old, err := openSession(o.scope(), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c := &conversation{session: old, Harness: &harness.Harness{Context: harness.Context{{Prompt: "old prompt", Answer: "private reply"}}}, interactive: true, live: true, cwd: ".", modelID: "same", engine: &engine{protocol: "chatgpt", base: chatGPTBase, key: account, effort: "high", state: &engineState{}}}
	defer func() { c.session.close() }()
	c.configureSwitch(o, o.bindingBase(chatGPTBase), account)
	if err := old.bind(c.Harness, c.bindingBase, account, "same"); err != nil {
		t.Fatal(err)
	}
	old.saved.Engine = c.engine.state
	if err := old.save(c.Harness); err != nil {
		t.Fatal(err)
	}
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("unexpected shell"); return "", nil }}
	c.actorStatus = func(context.Context) (string, error) { t.Fatal("unexpected team read"); return "", nil }
	chat := &Chat{c: c, ID: old.id, Model: "same", Mode: "Live Bash"}
	chat.describeRunner()
	sources := chat.Sources()
	if len(sources) != 2 || sources[1].String() != "Gateway" {
		t.Fatal(sources)
	}
	gateway := sources[1]
	list, err := chat.Catalog(gateway)(t.Context())
	if err != nil || !slices.Equal(list, []string{"same"}) {
		t.Fatal(list, err)
	}
	if prompt, err := chat.ReviewModel(gateway, "same"); err != nil || !strings.Contains(prompt, "ChatGPT → Gateway") || !strings.Contains(prompt, "tool inputs") || !strings.Contains(prompt, "live Bash") {
		t.Fatal(prompt, err)
	}
	if chat.SelectModel(gateway, "same", false) == nil {
		t.Fatal("inherited Bash")
	}
	t.Setenv("KB_API_KEY_OPENAI", "replacement")
	if chat.SelectModel(gateway, "same", true) == nil || chat.ID != old.id || c.actorStatus == nil || len(chat.History()) != 1 {
		t.Fatal("stale selection changed chat")
	}
	t.Setenv("KB_API_KEY_OPENAI", "gateway-secret")
	if err := chat.SelectModel(gateway, "same", true); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 || chat.ID == old.id || c.actorStatus != nil || len(chat.History()) != 1 || chat.Connection != "Gateway" || len(c.session.usage.Recent) != 0 {
		t.Fatal("switch lost history or submitted a turn")
	}
	args, err := chat.RestartArgs()
	if err != nil || !slices.Contains(args, "openai-chat") || slices.Contains(args, "--chatgpt") || slices.Contains(args, "--effort") {
		t.Fatal(args, err)
	}
	if _, err := chat.Submit(t.Context(), "new prompt", nil); err != nil || calls.Load() != 1 {
		t.Fatal(err)
	}
	if err := chat.Switch("", true); err != nil {
		t.Fatal("gateway fork", err)
	}
	c.gateway = &p
	plan := chat.Sources()[1]
	if plan.String() != "ChatGPT" {
		t.Fatal(plan)
	}
	login("account2")
	if chat.SelectModel(plan, planModel, true) == nil || len(chat.History()) != 2 {
		t.Fatal("accepted account substitution")
	}
	login("account1")
	if err := chat.SelectModel(plan, planModel, true); err != nil {
		t.Fatal(err)
	}
	if chat.Connection != "ChatGPT" || c.engine.key != account || c.engine.base != chatGPTBase || c.engine.effort != "high" || c.gateway != nil || len(chat.History()) != 2 || calls.Load() != 1 || !strings.Contains(c.engine.state.Items, "new prompt") || !strings.Contains(c.engine.state.Items, "private reply") {
		t.Fatal("gateway state carried into ChatGPT")
	}
	args, err = chat.RestartArgs()
	if err != nil || !slices.Contains(args, "--chatgpt") || !slices.Contains(args, "high") {
		t.Fatal(args, err)
	}
	if err := chat.ChangeModel("same", true); err != nil {
		t.Fatal(err)
	}
	if err := chat.Switch(old.id, false); err != nil || len(chat.History()) != 1 || chat.History()[0].Prompt != "old prompt" {
		t.Fatal("lost original chat", err)
	}
}

// Verifies: S2.7.6.
func TestGatewaySlashTypo(t *testing.T) {
	p, _ := runnerFixture(t)
	if _, _, _, canceled := p.connection(strings.NewReader("/quot\n"), io.Discard, true, ""); !canceled || p.changed {
		t.Fatal("stored slash command")
	}
	base, token := localGateway()
	p.Gateway, p.Model = fingerprint(p.dir, base, token), "/quot"
	if _, _, model, canceled := p.connection(strings.NewReader("correct\n"), io.Discard, true, ""); canceled || model != "correct" {
		t.Fatal("did not prompt again")
	}
}
