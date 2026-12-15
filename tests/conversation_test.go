package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"manager/internal/testenv"
)

// storedRun is one run of the protocol fixture that stored its
// conversation: start or resume, the session id and the project folder.
type storedRun struct{ mode, id, folder string }

// storedRuns reads the runs the protocol fixture stored, in order.
func storedRuns(t *testing.T, login string) []storedRun {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(login, "conversation"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var runs []storedRun
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		f := strings.Fields(line)
		runs = append(runs, storedRun{f[0], f[1], f[2]})
	}
	return runs
}

// gone reports whether nothing is at path, not even a link.
func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// The operator's text session on a Claude CLI account is one conversation
// the CLI keeps: its first turn stores it with the Actor's notes, and each
// later turn resumes it by the same id, without notes or the record line.
// Each Process holds only its own turn's spend though the CLI reports the
// conversation's growing totals, so a daily limit counts each turn once.
// The session's end removes the stored file, its folder and its lock. The
// CLI's own compaction stays on in the conversation of an Actor that
// starts on its notes.
// Verifies: F1.13, S1.9.2, F1.14, F1.23.
func TestConversation(t *testing.T) {
	testenv.NeedUserName(t)
	s, path, login, folder, env := hostSandbox(t)
	home := filepath.Dir(path)
	// Four turns of 15 tokens and $0.25 stay under these limits and a
	// fifth does not. Counted again on each turn, the conversation's
	// growing totals would pass both by the fourth.
	team := read(t, filepath.Join(s.dir, "compose.yaml"))
	write(t, filepath.Join(s.dir, "compose.yaml"), team+"    limits: {tokens: 60, cost: 1.1}\n")
	s.run("compose", "apply")
	var out bytes.Buffer
	cmd := talk(t.Context(), s, folder, env, &out)
	cmd.Stdin = strings.NewReader(strings.Repeat("host fixture turn\n", 5))
	if err := cmd.Run(); err != nil {
		t.Fatal(err, out.String())
	}
	meter := `^Manager meter: 1 model call, 15 tokens, .*\d+s elapsed$`
	inOrder(t, out.String(), "^turn 1 memory=true record=false replay=false$", meter, "^turn 2 memory=false record=false replay=false$", meter,
		"^turn 3 memory=false record=false replay=false$", meter, "^turn 4 memory=false record=false replay=false$", meter, "^token_limit$")
	runs := storedRuns(t, login)
	if len(runs) != 4 || runs[0].mode != "start" {
		t.Fatal(runs)
	}
	for _, r := range runs[1:] {
		if r != (storedRun{"resume", runs[0].id, runs[0].folder}) {
			t.Fatal(runs)
		}
	}
	var turns int
	for _, p := range s.registry().Processes {
		if p.Status != "succeeded" {
			continue
		}
		turns++
		if u := p.Usage; p.BackendID != runs[0].id || u == nil || u.Tokens == nil || u.Tokens.Input != 11 || u.Tokens.Output != 4 || u.CostUSD == nil || *u.CostUSD != 0.25 || u.Partial {
			t.Fatalf("%+v", p.Usage)
		}
	}
	stored := filepath.Join(login, "projects", runs[0].folder)
	if turns != 4 || !gone(filepath.Join(stored, runs[0].id+".jsonl")) || !gone(stored) {
		t.Fatal("the end left the conversation", turns)
	}
	if entries, err := os.ReadDir(filepath.Join(home, "conversations")); err != nil || len(entries) != 0 {
		t.Fatal("the end left a lock", entries, err)
	}
	s.checkPrivate()
}

// A conversation the CLI cannot resume, one it reports under another id
// and one too long for the model each fail their turn with a cause of
// their own and one line for the operator. The next turn starts a new
// conversation with the notes and the record line, as a first turn does.
// Verifies: F1.13, S1.9.2.
func TestConversationLost(t *testing.T) {
	testenv.NeedUserName(t)
	s, _, login, folder, env := hostSandbox(t)
	var out bytes.Buffer
	cmd := talk(t.Context(), s, folder, env, &out)
	cmd.Stdin = strings.NewReader(`host fixture turn
host fixture turn forget
host fixture turn
host fixture turn
host fixture turn other id
host fixture turn
host fixture turn too long
host fixture turn
`)
	if err := cmd.Run(); err != nil {
		t.Fatal(err, out.String())
	}
	fresh, next := "^turn 1 memory=true record=true replay=false$", "; your next turn starts a new conversation, so repeat what it needs to know$"
	inOrder(t, out.String(), "^turn 1 memory=true record=false replay=false$", "^turn 2 memory=false record=false replay=false$",
		"^conversation lost: the Claude CLI could not continue it"+next, "^driver_failed$", fresh,
		"^conversation lost: ", "^driver_failed$", fresh,
		"^conversation too long: the model cannot take more of it"+next, "^driver_failed$", fresh)
	var reasons []string
	for _, p := range s.registry().Processes {
		if p.Cause != nil {
			reasons = append(reasons, p.Cause.Reason)
		}
	}
	if !slices.Equal(reasons, []string{"conversation_lost", "conversation_lost", "conversation_too_long"}) {
		t.Fatal(reasons)
	}
	runs := storedRuns(t, login)
	ids := map[string]bool{}
	for _, r := range runs {
		ids[r.id] = true
	}
	if len(runs) != 7 || len(ids) != 4 || !gone(filepath.Join(login, "projects", runs[0].folder)) {
		t.Fatal(runs)
	}
}

// The first conversation of a session removes what its Actor's dead
// sessions left: a stored file no live session holds and lock files no one
// holds. A live session's file, a link in a file's place and another
// Actor's folder stay, and the operator is told of the link.
// Verifies: F1.13.
func TestConversationLeftovers(t *testing.T) {
	testenv.NeedUserName(t)
	s, path, login, folder, env := hostSandbox(t)
	home := filepath.Dir(path)
	session := func() string {
		t.Helper()
		var out bytes.Buffer
		cmd := talk(t.Context(), s, folder, env, &out)
		cmd.Stdin = strings.NewReader("host fixture turn\n")
		if err := cmd.Run(); err != nil {
			t.Fatal(err, out.String())
		}
		return out.String()
	}
	session()
	runs := storedRuns(t, login)
	if len(runs) != 1 {
		t.Fatal(runs)
	}
	stored := filepath.Join(login, "projects", runs[0].folder)
	put := func(dir, name string) string {
		t.Helper()
		if os.MkdirAll(dir, 0700) != nil || os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0600) != nil {
			t.Fatal("cannot leave", name)
		}
		return filepath.Join(dir, name)
	}
	const live, dead, stale = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"
	locks := filepath.Join(home, "conversations")
	held := put(stored, live+".jsonl")
	lock, err := os.OpenFile(put(locks, live+".lock"), os.O_RDWR, 0)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		t.Fatal("cannot hold a lock", err)
	}
	defer lock.Close()
	left, unheld := put(stored, dead+".jsonl"), put(locks, stale+".lock")
	target := put(filepath.Join(login, "elsewhere"), "keep")
	link := filepath.Join(stored, "44444444-4444-4444-8444-444444444444.jsonl")
	if os.Symlink(target, link) != nil {
		t.Fatal("cannot link")
	}
	key := sha256.Sum256([]byte("another Actor"))
	other := put(filepath.Join(login, "projects", hex.EncodeToString(key[:])), "55555555-5555-4555-8555-555555555555.jsonl")
	out := session()
	inOrder(t, out, "^Manager did not remove "+regexp.QuoteMeta(link)+": it is not a regular file", "^turn 1 memory=true")
	if !gone(left) || !gone(unheld) || gone(held) || gone(lock.Name()) || gone(link) || gone(target) || gone(other) {
		t.Fatal("the sweep took the wrong files", out)
	}
	runs = storedRuns(t, login)
	if len(runs) != 2 || runs[1].folder != runs[0].folder || !gone(filepath.Join(stored, runs[1].id+".jsonl")) {
		t.Fatal(runs)
	}
}

// Sessions in JSON mode, detached sessions and requests pass the Claude
// CLI what they always did, a fresh run that stores nothing. Only the
// operator's text session stores its conversation, in a project folder of
// its own, with every other argument the same.
// Verifies: F1.13, S1.9.2.
func TestConversationScope(t *testing.T) {
	testenv.NeedUserName(t)
	s := newSandbox(t)
	path := s.register("chat", "docker-agent\nmodel: anthropic/claude-sonnet-4-5")
	dir := realDir(t)
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
`, script(t, dir, "claude", claudeCLI), dir))
	// Each run's arguments with its session id left out, and its
	// environment's names.
	sent := func() ([]string, string) {
		args := claudeArgs(t, dir)
		if i := slices.Index(args, "--session-id"); i >= 0 {
			args[i+1] = "ID"
		}
		return args, read(t, filepath.Join(dir, "env"))
	}
	contains(t, s.input(`{"version":1,"request_id":"j1","input":{"prompt":"plain"}}`, "session", "chat", "--json"), `"result":"hello"`)
	jsonArgs, jsonEnv := sent()
	id := s.run("session", "chat", "--detach")
	defer s.command(t.Context(), "session", "chat", "--close", id).Run()
	contains(t, s.input("plain", "session", "chat", "--resume", id), "hello")
	detachedArgs, detachedEnv := sent()
	if !slices.Equal(jsonArgs, detachedArgs) || jsonEnv != detachedEnv || !slices.Contains(jsonArgs, "--no-session-persistence") ||
		strings.Contains(jsonEnv, "CLAUDE_CODE_PROJECT_DIR_NAME") {
		t.Fatal(jsonArgs, detachedArgs, jsonEnv, detachedEnv)
	}
	if answers, _ := s.chat("plain\n", "session", "chat"); answers != "hello" {
		t.Fatal(answers)
	}
	textArgs, textEnv := sent()
	if !slices.Equal(textArgs, slices.DeleteFunc(slices.Clone(jsonArgs), func(a string) bool { return a == "--no-session-persistence" })) ||
		textEnv != strings.Replace(jsonEnv, "CLAUDE_CONFIG_DIR\n", "CLAUDE_CODE_PROJECT_DIR_NAME\nCLAUDE_CONFIG_DIR\n", 1) {
		t.Fatal(textArgs, textEnv)
	}
}
