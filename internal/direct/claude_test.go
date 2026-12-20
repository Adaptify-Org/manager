package direct

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gohand "github.com/SARTHAK2511/GoHand"
	"manager/internal/harness"
)

func fakeClaude(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "manager-claude-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"MANAGER_API_KEY", "MANAGER_BASE_URL", "MANAGER_MODEL", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("MANAGER_HOME", home+"/state")
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "KB_API_KEY_OPENAI", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY"} {
		t.Setenv(name, "must-not-inherit")
	}
	body := `#!/bin/sh
set -eu
[ -z "${ANTHROPIC_API_KEY-}${CLAUDE_CODE_OAUTH_TOKEN-}${KB_API_KEY_OPENAI-}${ANTHROPIC_BASE_URL-}${OPENAI_API_KEY-}" ] || exit 11
[ "$PWD" != "$HOME" ] || exit 12
case "$*" in *'--restricted'*'--strict-mcp-config'*) ;; *) exit 13;; esac
case "$*" in *'auth status --json') cat "$HOME/status";exit;; esac
case "$*" in *'--no-session-persistence'*'--disable-slash-commands'*'--model sonnet'*) ;; *) exit 14;; esac
case "$*" in *'--mcp-config'*|*'secret prompt'*) exit 15;; esac
cat >> "$HOME/submitted"
echo '{"type":"system","subtype":"init","session_id":"new","tools":[],"apiKeySource":"none"}'
echo '{"type":"stream_event","session_id":"new","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"example"}}}'
echo '{"type":"result","session_id":"new","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"example","usage":{"input_tokens":8,"cache_creation_input_tokens":3,"cache_read_input_tokens":7,"output_tokens":2}}'
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return home
}

const validClaude = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max","email":"fixture@example.invalid","orgId":"test-org","configDirectory":"/fixture"}`

func claudeStatus(t *testing.T, home, status string) {
	t.Helper()
	if err := os.WriteFile(home+"/status", []byte(status), 0600); err != nil {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6. A wrong connection or changed account never receives a prompt.
func TestClaudeSubscription(t *testing.T) {
	home := fakeClaude(t)
	t.Chdir(home)
	for _, bad := range []string{`{"loggedIn":false}`, strings.Replace(validClaude, "claude.ai", "api_key", 1), strings.Replace(validClaude, "max", "free", 1), strings.Replace(validClaude, "firstParty", "other", 1)} {
		claudeStatus(t, home, bad)
		if err := Run([]string{"--claude", "-p", "secret prompt"}); err == nil {
			t.Fatal("wrong login accepted")
		}
	}
	claudeStatus(t, home, validClaude)
	for _, args := range [][]string{{"--claude", "--chatgpt"}, {"--claude", "--model", "gpt-6-luna"}, {"--claude", "--model", "claude-x --tools default"}, {"--claude", "--effort", "minimal"}, {"--claude", "--provider", "anthropic"}, {"--claude", "--trace"}} {
		if err := Run(append(args, "-p", "secret prompt")); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := os.Stat(home + "/submitted"); !os.IsNotExist(err) {
		t.Fatal("sent prompt during validation")
	}
	if err := Run([]string{"--claude", "--chat-only", "-p", "secret prompt"}); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"--provider", "claude-code", "--chat-only", "-c", "-p", "next"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(home + "/submitted")
	if err != nil || strings.Count(string(data), "secret prompt") != 2 || !strings.Contains(string(data), "example") {
		t.Fatal("missing history", err)
	}
	claudeStatus(t, home, strings.Replace(validClaude, "fixture@", "second@", 1))
	if err := Run([]string{"--claude", "--chat-only", "-c", "-p", "wrong"}); err == nil {
		t.Fatal("changed account resumed")
	}
	after, _ := os.ReadFile(home + "/submitted")
	if string(data) != string(after) {
		t.Fatal("wrong account received text")
	}
	s, err := openSession(claudeProtocol+":", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	raw, _ := os.ReadFile(filepath.Join(s.dir, "session.json"))
	if strings.Contains(string(raw), "fixture@") || strings.Contains(string(raw), "test-org") || s.saved.Transcript.Last.Input != 18 {
		t.Fatal("invalid usage or stored identity")
	}
}

// Verifies: S2.7.6, F1.12. Native replies are isolated, even with live grants.
func TestClaudeActorResponder(t *testing.T) {
	home := fakeClaude(t)
	claudeStatus(t, home, validClaude)
	exe, id, err := claudeIdentity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c := &conversation{Harness: &harness.Harness{Context: harness.Context{{Prompt: "personal history"}}, Tools: harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("shell used"); return "", nil }}}, interactive: true, live: true, engine: &engine{base: exe, key: id, protocol: claudeProtocol, state: &engineState{Instructions: "private instructions"}}}
	chat := &Chat{c: c, Model: "sonnet"}
	chat.Queue("personal queue")
	reply := chat.ActorResponder()
	answer, meter, err := reply(t.Context(), "builder", "isolated question")
	if err != nil || answer != "example" || meter.Input != 18 {
		t.Fatal(err, answer, meter)
	}
	data, _ := os.ReadFile(home + "/submitted")
	if strings.Contains(string(data), "personal") || strings.Contains(string(data), "private instructions") || !strings.Contains(string(data), "isolated question") {
		t.Fatal("leaked personal context")
	}
	claudeStatus(t, home, strings.Replace(validClaude, "test-org", "other-org", 1))
	if _, _, err := reply(t.Context(), "builder", "wrong"); err == nil {
		t.Fatal("changed signer")
	}
}

// Verifies: S2.7.6. No credential substitution or retry after tool execution.
func TestClaudePauseAndReview(t *testing.T) {
	home := fakeClaude(t)
	claudeStatus(t, home, validClaude)
	picked, err := (ModelSource{protocol: claudeProtocol}).Pin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exe, id, err := picked.resolve()
	if err != nil {
		t.Fatal(err)
	}
	claudeStatus(t, home, `{"loggedIn":false}`)
	retries := 0
	var stream string
	host := gohand.Host{Base: exe, Key: id, Model: "sonnet", RecoverAuth: func(int, bool) bool { retries++; claudeStatus(t, home, validClaude); return retries == 1 }, Text: func(s string) { stream += s }}
	if out, err := runClaude(t.Context(), host, nil, "secret prompt"); err != nil || out != "example" || stream != out || retries != 1 {
		t.Fatal(out, err, stream, retries)
	}
	claudeStatus(t, home, strings.Replace(validClaude, "test-org", "changed", 1))
	if _, _, err := picked.resolve(); err == nil {
		t.Fatal("accepted stale choice")
	}
	if _, err := runClaude(t.Context(), host, nil, "private"); !errors.Is(err, errClaudeAccount) || retries != 1 {
		t.Fatal("retried wrong identity")
	}
	for _, calls := range []int{0, 1} {
		b := &claudeTools{calls: calls}
		_, err := b.read(strings.NewReader(`{"type":"result","error":"authentication_failed"}`))
		if errors.Is(err, errClaudeSignIn) != (calls == 0) {
			t.Fatal("unsafe retry", calls)
		}
	}
	b := &claudeTools{host: gohand.Host{Execute: func(gohand.Invocation, string) (string, string, error) { return "", "", nil }, ManagerTools: []string{"list"}, ManagerValid: func(string) bool { return true }, Manager: func(gohand.Invocation, string, string) (string, error) { return "", nil }}}
	b.server()
	if !slices.Equal(b.names, []string{"mcp__manager__bash", "mcp__manager__list"}) || b.accept([]string{"Bash"}) {
		t.Fatal("wrong tool set", b.names)
	}
}

// Verifies: S2.7.6. A full model ID, an effort level and this turn's images
// reach the official client; terminal tools follow the user's grant.
func TestClaudeModelEffortAndImages(t *testing.T) {
	home := fakeClaude(t)
	claudeStatus(t, home, validClaude)
	body := `#!/bin/sh
set -eu
case "$*" in *'auth status --json') cat "$HOME/status";exit;; esac
printf '%s\n' "$*" > "$HOME/args"
cat > "$HOME/stdin"
echo '{"type":"system","subtype":"init","session_id":"new","tools":[],"apiKeySource":"none"}'
echo '{"type":"result","session_id":"new","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"seen","usage":{"input_tokens":1,"output_tokens":1}}'
`
	if err := os.WriteFile(filepath.Join(home, ".local", "bin", "claude"), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	exe, id, err := claudeIdentity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	host := gohand.Host{Base: exe, Key: id, Model: "claude-opus-5-5", Effort: "high", Images: []string{"data:image/png;base64,aGVsbG8="}}
	if out, err := runClaude(t.Context(), host, nil, "what is this"); err != nil || out != "seen" {
		t.Fatal(out, err)
	}
	args, _ := os.ReadFile(home + "/args")
	for _, want := range []string{"--model claude-opus-5-5", "--effort high", "--input-format stream-json"} {
		if !strings.Contains(string(args), want) {
			t.Fatal("missing", want, string(args))
		}
	}
	var sent struct {
		Type    string
		Message struct {
			Role    string
			Content []struct {
				Type, Text string
				Source     struct {
					Type  string
					Media string `json:"media_type"`
					Data  string
				}
			}
		}
	}
	stdin, _ := os.ReadFile(home + "/stdin")
	if err := json.Unmarshal(stdin, &sent); err != nil || sent.Type != "user" || sent.Message.Role != "user" || len(sent.Message.Content) != 2 {
		t.Fatal(string(stdin), err)
	}
	text, image := sent.Message.Content[0], sent.Message.Content[1]
	if text.Type != "text" || !strings.Contains(text.Text, `"current_user_request":"what is this"`) || image.Type != "image" || image.Source.Type != "base64" || image.Source.Media != "image/png" || image.Source.Data != "aGVsbG8=" {
		t.Fatal(string(stdin))
	}
	host.Images, host.Effort = nil, ""
	if _, err := runClaude(t.Context(), host, nil, "plain"); err != nil {
		t.Fatal(err)
	}
	if args, _ = os.ReadFile(home + "/args"); strings.Contains(string(args), "--effort") {
		t.Fatal("unrequested flags", string(args))
	}
	for _, bad := range []gohand.Host{{Base: exe, Key: id, Model: "gpt-6-luna"}, {Base: exe, Key: id, Model: "sonnet", Effort: "none"}, {Base: exe, Key: id, Model: "sonnet", Images: []string{"https://example.invalid/a.png"}}} {
		if _, err := runClaude(t.Context(), bad, nil, "no"); err == nil {
			t.Fatal("accepted", bad.Model, bad.Effort, bad.Images)
		}
	}
	// The picker lists what the client reports, without a prompt, and keeps
	// the aliases when the client cannot answer.
	if got := claudeCatalog(t.Context()); !slices.Equal(got, claudeModels) {
		t.Fatal("no fallback", got)
	}
	catalog := `#!/bin/sh
set -eu
case "$*" in *'--model'*) exit 16;; esac
cat > "$HOME/catalog-stdin"
echo '{"type":"system","subtype":"init"}'
echo '{"type":"control_response","response":{"subtype":"success","request_id":"models","response":{"models":[{"value":"default","resolvedModel":"claude-opus-5-5"},{"value":"opus","resolvedModel":"claude-opus-5-5"},{"value":"fable","resolvedModel":"claude-fable-5-2"},{"value":"bad alias","resolvedModel":"gpt-6-luna"}]}}}'
`
	if err := os.WriteFile(filepath.Join(home, ".local", "bin", "claude"), []byte(catalog), 0700); err != nil {
		t.Fatal(err)
	}
	if got := claudeCatalog(t.Context()); !slices.Equal(got, []string{"opus", "fable", "claude-opus-5-5", "claude-fable-5-2"}) {
		t.Fatal("wrong catalog", got)
	}
	if sent, _ := os.ReadFile(home + "/catalog-stdin"); !strings.Contains(string(sent), `"subtype":"initialize"`) || strings.Contains(string(sent), `"type":"user"`) {
		t.Fatal("catalog sent a prompt", string(sent))
	}
	terminal := func(gohand.Invocation) (string, error) { return "", nil }
	for write, want := range map[bool][]string{false: {"mcp__manager__terminal_read"}, true: {"mcp__manager__terminal_read", "mcp__manager__terminal_propose"}} {
		b := &claudeTools{host: gohand.Host{Terminal: terminal, TerminalWrite: write}}
		b.server()
		if !slices.Equal(b.names, want) {
			t.Fatal("wrong terminal tools", write, b.names)
		}
	}
}

// Verifies: S2.7.6. A tab is inert until selected. A confirmed switch gets
// neither the old contact grants nor old instructions, tasks or history.
func TestClaudePickerAndSetup(t *testing.T) {
	home := fakeClaude(t)
	t.Chdir(home)
	t.Setenv("KB_OPENAI_BASE_URL", "http://127.0.0.1:1/v1")
	t.Setenv("KB_API_KEY_OPENAI", "gateway")
	p, err := loadPreferences(false)
	if err != nil {
		t.Fatal(err)
	}
	ui := func(context.Context, *Chat) error { return nil }
	o := options{protocol: "openai-chat", terminal: ui, setup: true}
	var out strings.Builder
	if _, err := o.chooseRunner(&p, strings.NewReader("3\n"), &out); err != nil || o.protocol != claudeProtocol || !strings.Contains(out.String(), "Pro/Max") {
		t.Fatal(out.String(), err)
	}
	claudeStatus(t, home, validClaude)
	c := &conversation{Harness: &harness.Harness{Context: harness.Context{{Prompt: "other", Answer: "prior reply"}}}, interactive: true, live: true, actorStatus: func(context.Context) (string, error) { return "old", nil }, messaging: &ActorMessaging{}, modelID: "model", engine: &engine{base: "http://127.0.0.1:1/v1", key: "gateway", protocol: "openai-chat", state: &engineState{}}}
	c.configureSwitch(options{protocol: "openai-chat", shell: true}, c.engine.base, c.engine.key)
	chat := &Chat{c: c}
	chat.describeRunner()
	sources := chat.Sources()
	if len(sources) != 2 || sources[1].String() != "Claude" {
		t.Fatal(sources)
	}
	target, err := sources[1].Pin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if chat.SelectModel(target, "sonnet", false) == nil {
		t.Fatal("inherited shell")
	}
	if err := chat.SelectModel(target, "sonnet", true); err != nil {
		t.Fatal(err)
	}
	if len(chat.History()) != 1 || chat.History()[0].Answer != "prior reply" || c.actorStatus != nil || c.messaging != nil || chat.Connection != "Claude" {
		t.Fatal("inherited state")
	}
	if _, err := os.Stat(home + "/submitted"); !os.IsNotExist(err) {
		t.Fatal("model call during selection")
	}
}

// Verifies: S2.7.6. A rejected reply names the check that failed, in fixed
// words and the client's own enum values, never in reply text.
func TestClaudeReplyReason(t *testing.T) {
	const start = `{"type":"system","subtype":"init","session_id":"1","tools":[]}` + "\n"
	const done = `{"type":"result","session_id":"1","is_error":false,"subtype":"success","stop_reason":"end_turn","result":"ok"}` + "\n"
	for _, tc := range []struct{ stream, want string }{
		{start + `{"type":"result","session_id":"1","is_error":false,"subtype":"success","stop_reason":"refusal","result":"private text"}`, "result success, stop refusal"},
		{start + `{"type":"assistant","session_id":"1","error":"max_output_tokens","api_error_status":400}` + "\n" + `{"type":"result","session_id":"1","is_error":true,"subtype":"error_during_execution","terminal_reason":"model_error","api_error_type":"invalid_request_error","result":"private text"}`, "result error_during_execution, stop none, marked as error, ended model_error, API error max_output_tokens, type invalid_request_error, HTTP 400"},
		{start + `{"type":"result","session_id":"1","subtype":"success","stop_reason":"Private Text","result":"x"}`, "result success, stop other, no error flag"},
		{start + `{"type":"result","session_id":"1","is_error":false,"subtype":"success","stop_reason":"end_turn","result":" "}`, "final message had no text"},
		{start + done + `{"type":"system","session_id":"1"}`, "output continued after the result: system"},
		{start + `{"type":"assistant","session_id":"2"}`, "event from another session: assistant"},
		{start + `{"type":"keep_alive"}`, "event without a session ID: keep_alive"},
		{start + `private text`, "a line was not JSON"},
		{start + `{"type":"result","session_id":"1","result":7}`, "a line had an unexpected field type"},
		{start + `{"type":"result","session_id":"1","is_error":false,"subtype":"success","stop_reason":"end_turn","result":"ok","usage":{"input_tokens":-1}}`, "usage out of range"},
		{start + `{"type":"assistant","session_id":"1","message":"` + strings.Repeat("x", 4<<20) + `"}`, "a line exceeded 4 MB"},
		{start, "output ended without a result"},
	} {
		_, err := new(claudeTools).read(strings.NewReader(tc.stream))
		if !errors.Is(err, errClaudeReply) || err.Error() != errClaudeReply.Error()+" · "+tc.want {
			t.Fatalf("want %q, got %v", tc.want, err)
		}
	}
	// Optional fields of an unexpected type never fail a good turn.
	if out, err := new(claudeTools).read(strings.NewReader(start + strings.Replace(done, `"result":"ok"`, `"result":"ok","api_error_status":"x","api_error_type":7,"terminal_reason":{}`, 1))); err != nil || out != "ok" {
		t.Fatal(out, err)
	}
	home := fakeClaude(t)
	claudeStatus(t, home, validClaude)
	picked, err := (ModelSource{protocol: claudeProtocol}).Pin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	exe, id, err := picked.resolve()
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(exe)
	body, _, cut := strings.Cut(string(script), "echo '{\"type\":\"stream_event\"")
	if err != nil || !cut || os.WriteFile(exe, []byte(body+"exit 7\n"), 0700) != nil {
		t.Fatal(err, cut)
	}
	if _, err := runClaude(t.Context(), gohand.Host{Base: exe, Key: id, Model: "sonnet"}, nil, "x"); !errors.Is(err, errClaudeReply) || !strings.HasSuffix(err.Error(), "output ended without a result · exit 7") {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6. A reply stopped by the context limit says so and what to
// do, and warns when work already ran.
func TestClaudeContextFull(t *testing.T) {
	const start = `{"type":"system","subtype":"init","session_id":"1","tools":[]}` + "\n"
	stopped := func(ended string) string {
		return start + `{"type":"result","session_id":"1","is_error":true,"subtype":"success","stop_reason":"stop_sequence","terminal_reason":"` + ended + `","result":"private text"}`
	}
	for _, ended := range []string{"blocking_limit", "prompt_too_long", "rapid_refill_breaker"} {
		_, err := new(claudeTools).read(strings.NewReader(stopped(ended)))
		if err == nil || err.Error() != errClaudeContext.Error() || !errors.Is(err, errClaudeContext) || errors.Is(err, errClaudeReply) {
			t.Fatal(ended, err)
		}
	}
	_, err := (&claudeTools{calls: 1}).read(strings.NewReader(stopped("blocking_limit")))
	if err == nil || err.Error() != "Claude Code context full after work started · check edits, then ask the agent to trim its context" || !errors.Is(err, errClaudeContext) || errors.Is(err, errClaudeReply) {
		t.Fatal(err)
	}
	// Any other end reason keeps the generic rejection.
	_, err = new(claudeTools).read(strings.NewReader(stopped("model_error")))
	if !errors.Is(err, errClaudeReply) || errors.Is(err, errClaudeContext) || !strings.Contains(err.Error(), "ended model_error") {
		t.Fatal(err)
	}
	// A clean turn is unaffected by its end reason.
	if out, err := new(claudeTools).read(strings.NewReader(start + `{"type":"result","session_id":"1","is_error":false,"subtype":"success","stop_reason":"end_turn","terminal_reason":"completed","result":"ok"}`)); err != nil || out != "ok" {
		t.Fatal(out, err)
	}
}
