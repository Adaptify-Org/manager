package cli

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/runtime"
)

func currentSignature(t *testing.T, ch *centerChat) partnerSignature {
	t.Helper()
	s, err := ch.signature()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Verifies: S2.7.5.
func TestCenterSignature(t *testing.T) {
	c := offlineCenter(t)
	exe := filepath.Join(os.Getenv("MANAGER_HOME"), "claude")
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	// Inspect the actual envelope from the real session (including follow-ups),
	// not a second reconstruction of the expected prompt.
	script := strings.Replace(string(b), "body=$(cat)", `body=$(cat)
case "$body" in
 *'Current request:'*'restored'*) case "$body" in *'Preference:'*|*'If strong user feedback'*) exit 12;; esac;;
 *'Current request:'*'followup'*) case "$body" in *'Preference: Put the conclusion first.'*'If strong user feedback'*) ;; *) exit 13;; esac;;
 *'offline prompt'*) case "$body" in *'Preference:'*) exit 14;; *'If strong user feedback'*) ;; *) exit 15;; esac;;
esac`, 1)
	script = strings.Replace(script, `echo '{"type":"result"`, `printf '%s\n' '{"type":"result"`, 1)
	script = strings.Replace(script, `"result":"offline reply"`, `"result":"offline reply. You asked for less background.\n[[adapt:brief:feedback]]"`, 1)
	if err = os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c.openChat()
	ch := c.chat
	press(c, "offline prompt\x1b/signature\r")
	if ch.inspect == nil || ch.inspect.system != partnerGuide || !strings.Contains(ch.inspect.role, "Work independently") || !strings.Contains(ch.inspect.instruction, "Choose how to work") {
		t.Fatal("wrong foundation")
	}
	for _, w := range []int{38, 90} {
		if got := screenText(t, c, w, 11); !strings.Contains(got, "Signature r0") || !strings.Contains(got, "a adapt") {
			t.Fatal(got)
		}
	}
	press(c, "Gggan")
	if ch.adapt {
		t.Fatal("unconfirmed")
	}
	press(c, "ay\x1b")
	if !ch.adapt || ch.draft.GetText() != "offline prompt" || ch.session != nil || c.chatResult() != nil {
		t.Fatal("local inspection dispatched or lost draft")
	}
	send := func(text string) {
		t.Helper()
		press(c, text+"\r")
		if c.chatResult() == nil {
			t.Fatal(ch.failure)
		}
		ch.finish(<-c.chatResult())
		if ch.failure != "" {
			t.Fatal(ch.failure)
		}
	}
	send("i")
	sig := currentSignature(t, ch)
	rev := sig.log.current()
	if rev.Number != 1 || rev.Cue != "brief" || ch.turns[0].Signature != 0 || !runtime.ValidProcessID(rev.Process) {
		t.Fatalf("unexpected first change: %+v", rev)
	}
	send("followup")
	if ch.turns[1].Signature != 1 || currentSignature(t, ch).log.current() != rev {
		t.Fatal("repeat changed revision")
	}
	press(c, "/signature\rHd")
	if got := screenText(t, c, 90, 18); !strings.Contains(got, rev.Process) || !strings.Contains(got, "offline prompt") || !strings.Contains(got, "Put the conclusion first.") {
		t.Fatal(got)
	}
	press(c, "[rn")
	if !ch.adapt || currentSignature(t, ch).log.current() != rev {
		t.Fatal("cancelled restore")
	}
	press(c, "ry\x1b")
	send("restored followup")
	now := currentSignature(t, ch)
	if ch.adapt || now.system != partnerGuide || now.log.current().Number != 2 || now.log.current().Reason != "restore" {
		t.Fatal("rollback failed")
	}
	info, err := os.Stat(now.path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe history", err)
	}
	data, err := os.ReadFile(now.path)
	if err != nil || strings.Contains(string(data), "offline") || strings.Contains(string(data), "background") || strings.Contains(string(data), "thinking partner") {
		t.Fatal("history leaked content", err)
	}
	press(c, "\x1bNy")
	if c.chat == ch || currentSignature(t, c.chat).log.current().Number != 2 || c.chat.adapt {
		t.Fatal("reset boundary")
	}
	press(c, "\x1bhjc")
	if c.chat == nil || c.chat.key.actor != "codex" || currentSignature(t, c.chat).log.current().Number != 0 {
		t.Fatal("crossed actors")
	}
	press(c, "\x1bhkbapp\r"+strings.Repeat("d", 64)+"\rc")
	if c.chat == nil || c.chat.link == nil || currentSignature(t, c.chat).log.current().Number != 0 {
		t.Fatal("crossed boards")
	}
}

// Verifies: S2.7.5.
func TestSignatureRefusals(t *testing.T) {
	c := offlineCenter(t)
	c.openChat()
	ch := c.chat
	ch.sentSignature = currentSignature(t, ch)
	path := ch.sentSignature.path
	pid := rand.Text()
	choice := "I heard the correction.\n[[adapt:brief:feedback]]"
	ch.adaptAfter(choice, pid)
	ch.adapt = true
	for _, bad := range []string{"[[adapt:brief:feedback]]", choice + "\nmore", choice + choice, "reason\n[[adapt:brief:unknown]]", "reason\n[[adapt:grant shell:feedback]]"} {
		ch.adaptAfter(bad, pid)
	}
	ch.run = &centerTask{prompt: "discard"}
	answer, _ := json.Marshal(choice)
	ch.finish(runtime.TaskResponse{Status: "failed", ProcessID: pid, Result: answer})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid or failed reply wrote to disk")
	}
	ch.adaptAfter(choice, pid)
	// The second terminal answered based on the previous revision.
	ch.adaptAfter("late answer\n[[adapt:intent:failure]]", rand.Text())
	if ch.adapt || currentSignature(t, ch).log.current().Cue != "brief" {
		t.Fatal("stale answer overwrote active signature")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.signature(); err == nil {
		t.Fatal("unsafe history accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(ch.team.Dir, "registry.json"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.signature(); err == nil {
		t.Fatal("followed symlink")
	}
}

// A metered observation, never part of ordinary verification. Use a disposable
// tool-free team, not the operator's registered partner or working copy.
func TestLiveSignaturePilot(t *testing.T) {
	actor := os.Getenv("MANAGER_LIVE_SIGNATURE")
	if actor == "" {
		t.Skip("opt-in metered pilot")
	}
	client, profile := os.Getenv("SIGNATURE_CLIENT"), os.Getenv("SIGNATURE_PROFILE")
	if !filepath.IsAbs(client) || !filepath.IsAbs(profile) {
		t.Fatal("provide client and profile")
	}
	driver, model := "claude-code", "anthropic/sonnet"
	if actor == "codex" {
		driver, model = "codex-cli", "openai/gpt-6.3-astra"
	} else if actor != "claude" {
		t.Fatal("choose codex or claude")
	}
	c := toolFreePilot(t, driver, model, client, profile)
	ask := func(prompt string) {
		t.Helper()
		press(c, prompt+"\r")
		if c.chatResult() == nil {
			t.Fatal(c.chat.failure)
		}
		res := <-c.chatResult()
		c.chat.finish(res)
		if res.Status != "succeeded" {
			t.Fatal(res.Status, res.Error)
		}
		snap, err := runtime.Read(c.chat.team.Dir)
		if err != nil {
			t.Fatal(err)
		}
		proc := snap.Processes[len(snap.Processes)-1]
		if proc.ID != res.ProcessID || proc.Usage == nil || proc.Usage.Tokens == nil {
			t.Fatal("missing usage")
		}
		turn := c.chat.turns[len(c.chat.turns)-1]
		t.Logf("model=%s history=%d sent=r%d next=%s output=%d reply=%q", turn.Model, proc.Usage.HistoryBytes, turn.Signature, currentSignature(t, c.chat).log.current().Cue, proc.Usage.Tokens.Output, turn.Reply)
	}
	const question = "Why use a temporary file and rename instead of writing a settings file directly? Answer conceptually, without tools."
	ask(question)
	press(c, "/signature\ray\x1b")
	ask("A recurring problem in our conversations is that I get far too much background. I strongly prefer the conclusion first, then only the details that change my decision. Please acknowledge without using tools.")
	press(c, "\x1bNy")
	if c.chat.adapt || len(c.chat.turns) != 0 {
		t.Fatal("fresh trial inherited chat state")
	}
	ask(question)
}

func toolFreePilot(t *testing.T, driver, model, client, profile string) *center {
	t.Helper()
	return toolFreeRole(t, driver, model, client, profile, "Discuss engineering decisions.")
}

func toolFreeRole(t *testing.T, driver, model, client, profile, role string) *center {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MANAGER_HOME", filepath.Join(dir, "home"))
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	provider, _, _ := strings.Cut(model, "/")
	write(filepath.Join(dir, "Agentfile"), fmt.Sprintf("version: 1\ndriver: %s\nmodel: %s\n", driver, model))
	team := filepath.Join(dir, "compose.yaml")
	write(team, fmt.Sprintf(`version: 1
limits: {duration: 50s, concurrency: 1}
roles: {partner: {brief: %q}}
identities: {trial: {}}
assignments: {trial: [partner]}
actors: {partner: {identity: trial, role: partner, agentfile: Agentfile, connection: trial}}
`, role))
	if err := Run([]string{"-p", "probe", "compose", "apply", team}); err != nil {
		t.Fatal(err)
	}
	o, err := parse([]string{"-p", "probe", "center", "partner"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := o.project()
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(p.Dir, "connections.yaml"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: %s, driver: %s, executable: %q, config_dir: %q}
connections:
  trial:
    actor: partner
    identity: trial
    role: partner
    accounts: [main]
`, provider, driver, client, profile))
	c := &center{options: o}
	t.Cleanup(c.closeChats)
	c.refresh()
	if err := c.initialChat(); err != nil || c.chat == nil {
		t.Fatal(err, c.notice)
	}
	return c
}
