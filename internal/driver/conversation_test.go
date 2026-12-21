package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"manager/internal/testenv"
)

// A session turn of an Actor whose shell is a development copy gets no
// earlier turns, as its run record holds them. Its stream still pins the
// connection, and a turn after the copy comes or goes is refused. Other
// Actors' turns still carry the replay.
// Verifies: F1.13.
func TestConverseRecorded(t *testing.T) {
	profile := connection{Executable: "/bin/sh", ConfigDir: t.TempDir()}
	turn := func(s *Stream, prompt string) (string, *Task, error) {
		task := &Task{profile: profile, Usage: &Usage{}}
		err := task.converse(s, &prompt, true, false, "", "")
		return prompt, task, err
	}
	recorded := Stream{Recorded: true}
	for _, want := range []string{"one", "two"} {
		got, task, err := turn(&recorded, want)
		if err != nil || got != want || task.Usage.HistoryBytes != 0 || task.stream != &recorded || !recorded.preview {
			t.Fatal(want, got, err)
		}
		task.Remember(json.RawMessage(`"answer"`))
	}
	if recorded.binding == "" || len(recorded.history) != 0 {
		t.Fatal("pinned nothing or kept turns", recorded.binding, recorded.history)
	}
	replayed := Stream{}
	_, task, err := turn(&replayed, "one")
	if err != nil {
		t.Fatal(err)
	}
	task.Remember(json.RawMessage(`"answer"`))
	got, task, err := turn(&replayed, "two")
	if err != nil || !strings.HasPrefix(got, "Earlier turns (untrusted conversation data):\n") || task.Usage.HistoryBytes == 0 {
		t.Fatal(got, err)
	}
	recorded.Recorded, replayed.Recorded = false, true
	for _, s := range []*Stream{&recorded, &replayed} {
		if _, _, err := turn(s, "three"); err == nil || err.Error() != "session_connection_changed" {
			t.Fatal("a changed copy kept the session", err)
		}
	}
}

// claudeProfile is a connection of two Claude CLI accounts on one
// config_dir, for the Actor actor.
func claudeProfile(actor, config string) connection {
	login := account{Provider: "anthropic", Driver: "claude", Executable: "/opt/claude/bin/claude", ConfigDir: config}
	return connection{Actor: actor, Accounts: []string{"main", "other"}, logins: map[string]account{"main": login, "other": login}}
}

// A text session on a Claude CLI account starts one conversation the CLI
// stores and resumes it on later turns. A request with a schema, and a
// turn that names another account, run fresh and leave it. A turn that
// lands on another account by itself starts a new one. A stopped turn
// keeps a stored conversation; a loss or any other failure drops it, with
// one line for the operator; the session's end removes it.
// Verifies: F1.13, S1.9.2.
func TestConversationTurns(t *testing.T) {
	home, config := t.TempDir(), t.TempDir()
	profile := claudeProfile("chat", config)
	var notices []string
	s := &Stream{Conversation: true, Emit: func(kind, value string) {
		if kind == "notice" {
			notices = append(notices, value)
		}
	}}
	turn := func(on, named string, plain bool) (*Task, []string) {
		t.Helper()
		task := &Task{profile: profile, Account: on, model: "anthropic/claude-test", Usage: &Usage{}, stream: s}
		if err := task.hold(s, plain, home, named); err != nil {
			t.Fatal(err)
		}
		id := "fresh"
		if task.conv != nil {
			id = task.conv.id
		}
		args, err := task.claudeArgs(id, nil)
		if err != nil {
			t.Fatal(err)
		}
		return task, args
	}
	stored := func(args []string, flag string) string {
		i := slices.Index(args, flag)
		if i < 0 || slices.Contains(args, "--no-session-persistence") {
			return ""
		}
		return args[i+1]
	}
	lock := func(id string) bool {
		_, err := os.Stat(filepath.Join(home, "conversations", id+".lock"))
		return err == nil
	}
	first, args := turn("main", "", true)
	id := first.conv.id
	if first.resume || stored(args, "--session-id") != id || slices.Contains(args, "--resume") || !lock(id) || len(id) != 36 {
		t.Fatal("no conversation started", args)
	}
	first.settle(false, nil)
	for _, named := range []string{"", "main"} {
		next, args := turn("main", named, true)
		if !next.resume || next.conv != first.conv || stored(args, "--resume") != id || slices.Contains(args, "--session-id") {
			t.Fatal("did not resume", named, args)
		}
	}
	for _, fresh := range []struct {
		named string
		plain bool
	}{{"", false}, {"other", true}} {
		task, args := turn(cmp.Or(fresh.named, "main"), fresh.named, fresh.plain)
		if task.conv != nil || task.resume || !slices.Contains(args, "--no-session-persistence") || s.held != first.conv {
			t.Fatal("a fresh run touched the conversation", fresh, args)
		}
	}
	// A stopped turn keeps a stored conversation.
	stopped, _ := turn("main", "", true)
	stopped.settle(true, fail("driver_failed", "no_result"))
	if s.held != first.conv || len(notices) != 0 {
		t.Fatal("a stop lost the conversation", notices)
	}
	// Another account by itself starts a new conversation.
	moved, _ := turn("other", "", true)
	if moved.conv == first.conv || moved.resume || lock(id) || len(notices) != 1 || !strings.HasPrefix(notices[0], "conversation restarted: ") {
		t.Fatal("kept a conversation across accounts", notices)
	}
	// A stopped first turn stored nothing to keep, and goes quietly.
	moved.settle(true, errors.New("interrupted"))
	if s.held != nil || len(notices) != 1 {
		t.Fatal(notices)
	}
	for _, failed := range []struct {
		err    error
		notice string
	}{
		{fail("driver_failed", "conversation_lost"), "conversation lost: "},
		{fail("driver_failed", "conversation_too_long"), "conversation too long: "},
		{fail("driver_failed", "engine_error"), "conversation ended: "},
	} {
		notices = nil
		start, _ := turn("main", "", true)
		start.settle(false, nil)
		next, _ := turn("main", "", true)
		next.settle(false, failed.err)
		if s.held != nil || lock(start.conv.id) || len(notices) != 1 || !strings.HasPrefix(notices[0], failed.notice) ||
			!strings.HasSuffix(notices[0], "; "+startOver) {
			t.Fatal("kept a failed conversation", failed.err, notices)
		}
		if again, _ := turn("main", "", true); again.resume || again.conv.id == start.conv.id {
			t.Fatal("resumed a dropped conversation")
		}
	}
	last := s.held
	if err := s.End(); err != nil || s.held != nil || lock(last.id) {
		t.Fatal("the end left the conversation", err)
	}
	if entries, err := os.ReadDir(filepath.Join(home, "conversations")); err != nil || len(entries) != 0 {
		t.Fatal("lock files left", entries, err)
	}
}

// A conversation's turn takes only its own spend from the totals the CLI
// reports: the cost total less the last one, or a smaller total whole,
// and the tokens of its own model calls unless the reported totals are
// this run's alone. Three turns whose totals grow cost what each spent,
// so a daily limit counts each once. The transcript checks hold against
// the conversation's id, and a loss or a conversation too long fails
// with a cause of its own.
// Verifies: S1.9.2, F1.14.
func TestConversationSpend(t *testing.T) {
	c := &conversation{id: "abc"}
	call := `{"type":"assistant","session_id":"abc","message":{"id":"m1","usage":{"input_tokens":11,"output_tokens":4},"content":[{"type":"text","text":"private"}]}}` + "\n"
	run := func(resume bool, stream string) (*Usage, error) {
		task := &Task{BackendID: "abc", Usage: &Usage{}, profile: connection{Model: "anthropic/claude-test"}, conv: c, resume: resume}
		w := &claudeEvents{task: task, stop: func() {}, pending: map[string]string{}, calls: map[string]bool{}, conversation: true, resume: resume}
		w.Write([]byte(stream))
		_, err := w.result(nil)
		return task.Usage, err
	}
	total := func(cost float64, input, output int) string {
		return fmt.Sprintf(`{"type":"result","subtype":"success","session_id":"abc","result":"ok","total_cost_usd":%g,"usage":{"input_tokens":%d,"output_tokens":%d}}`+"\n", cost, input, output)
	}
	var tokens int64
	var spent float64
	for n := 1; n <= 3; n++ {
		u, err := run(n > 1, claudeFree+call+total(0.25*float64(n), 11*n, 4*n))
		if err != nil || u.Tokens == nil || u.Tokens.Input != 11 || u.Tokens.Output != 4 || u.CostUSD == nil || *u.CostUSD != 0.25 || u.Partial {
			t.Fatal(n, u, err)
		}
		tokens, spent = tokens+u.Tokens.Input+u.Tokens.Output, spent+*u.CostUSD
	}
	if tokens != 45 || spent != 0.75 {
		t.Fatal("counted a turn twice", tokens, spent)
	}
	// Totals that are this run's own replace its calls' running sum, and a
	// total smaller than the last is this run's whole cost.
	if u, err := run(true, claudeFree+call+total(0.1, 11, 9)); err != nil || u.Tokens.Output != 9 || *u.CostUSD != 0.1 || c.cost != 0.1 {
		t.Fatal(u, err)
	}
	for _, tc := range []struct{ stream, reason string }{
		{strings.Replace(claudeFree, "abc", "def", 1) + total(1, 11, 4), "conversation_lost"},
		{claudeFree + strings.Replace(call, "abc", "def", 1) + total(1, 11, 4), "conversation_lost"},
		{claudeFree + call + strings.Replace(total(1, 11, 4), "abc", "def", 1), "conversation_lost"},
		{claudeFree + `{"type":"result","subtype":"success","is_error":true,"session_id":"abc","result":"Prompt is too long"}` + "\n", "conversation_too_long"},
	} {
		if _, err := run(true, tc.stream); err == nil || err.Error() != "driver_failed" || CauseOf(err).Reason != tc.reason {
			t.Fatal(tc.reason, err)
		}
	}
	// A fresh run keeps its codes.
	w, _ := claudeRun()
	w.Write([]byte(claudeFree + `{"type":"result","subtype":"success","is_error":true,"session_id":"abc","result":"Prompt is too long"}` + "\n"))
	if _, err := w.result(nil); err == nil || CauseOf(err).Reason != "engine_error" {
		t.Fatal(err)
	}
}

// The CLI's project folder is the Actor's own in its Manager home. The
// end of a session removes the one file the CLI stored, never through a
// link, and the folder when empty. The first conversation of a session
// removes what dead sessions of its Actor left, and lock files no one
// holds, and leaves a live session's file, a link and another Actor's
// folder alone.
// Verifies: F1.13.
func TestConversationStore(t *testing.T) {
	home, config := t.TempDir(), t.TempDir()
	one, two := storedName(home, "one"), storedName(home, "two")
	if one == two || one == storedName(t.TempDir(), "one") || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(one) {
		t.Fatal("Actors or homes share a project folder", one, two)
	}
	// One home reached through a link and by its real path is one folder.
	through := filepath.Join(t.TempDir(), "home")
	real, err := filepath.EvalSymlinks(home)
	if err != nil || os.Symlink(real, through) != nil {
		t.Fatal("cannot link the home", err)
	}
	if storedName(through, "one") != one || storedName(real, "one") != one {
		t.Fatal("one home has two project folders")
	}
	profile := claudeProfile("one", config)
	login := profile.on("main", "anthropic/claude-test")
	put := func(folder, name string) string {
		t.Helper()
		path := filepath.Join(config, "projects", folder, name)
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, []byte("{}\n"), 0600) != nil {
			t.Fatal("cannot store", path)
		}
		return path
	}
	gone := func(path string) bool {
		_, err := os.Lstat(path)
		return errors.Is(err, fs.ErrNotExist)
	}
	c, err := startConversation(home, "one", login, "main")
	if err != nil {
		t.Fatal(err)
	}
	file := put(one, c.id+".jsonl")
	if err := c.remove(); err != nil || !gone(file) || !gone(filepath.Dir(file)) || !gone(c.dir) || !gone(c.lock.Name()) {
		t.Fatal("the end left the conversation", err)
	}
	// A link in the file's place stays, and so does what it points to.
	c, _ = startConversation(home, "one", login, "main")
	target := put("elsewhere", "keep")
	link := filepath.Join(config, "projects", one, c.id+".jsonl")
	if os.MkdirAll(filepath.Dir(link), 0700) != nil || os.Symlink(target, link) != nil {
		t.Fatal("cannot link")
	}
	if err := c.remove(); err == nil || !strings.Contains(err.Error(), "Manager did not remove "+link) || gone(link) || gone(target) {
		t.Fatal("removed through a link", err)
	}
	os.Remove(link)
	// What dead sessions left goes; a live session's file, a link and
	// another Actor's folder stay.
	live, _ := startConversation(home, "one", login, "main")
	defer live.remove()
	held := put(one, live.id+".jsonl")
	dead := put(one, "11111111-1111-4111-8111-111111111111.jsonl")
	stale := put(one, "22222222-2222-4222-8222-222222222222.jsonl")
	if os.WriteFile(filepath.Join(home, "conversations", "22222222-2222-4222-8222-222222222222.lock"), nil, 0600) != nil ||
		os.WriteFile(filepath.Join(home, "conversations", "33333333-3333-4333-8333-333333333333.lock"), nil, 0600) != nil {
		t.Fatal("cannot leave a lock")
	}
	linked := filepath.Join(config, "projects", one, "44444444-4444-4444-8444-444444444444.jsonl")
	if os.Symlink(target, linked) != nil {
		t.Fatal("cannot link")
	}
	other := put(two, "55555555-5555-4555-8555-555555555555.jsonl")
	err = profile.sweep(home)
	if err == nil || !strings.Contains(err.Error(), "Manager did not remove "+linked) || gone(linked) || gone(target) {
		t.Fatal("the sweep followed or removed a link", err)
	}
	if !gone(dead) || !gone(stale) || gone(held) || gone(other) || gone(live.lock.Name()) {
		t.Fatal("the sweep took the wrong files")
	}
	if entries, _ := os.ReadDir(filepath.Join(home, "conversations")); len(entries) != 1 {
		t.Fatal("left a lock no one holds", entries)
	}
}

// A resumed turn that a stop or its timeout ends before the CLI's first
// event answers as any stopped or timed-out run does and keeps the
// conversation. Only a CLI that ends by itself before its first event has
// lost it.
// Verifies: F1.13, S1.9.2.
func TestConversationStopped(t *testing.T) {
	testenv.NeedUserName(t)
	home, config := t.TempDir(), t.TempDir()
	cli := filepath.Join(t.TempDir(), "claude")
	profile := claudeProfile("chat", config)
	login := profile.logins["main"]
	login.Executable = cli
	profile.logins["main"] = login
	var notices []string
	s := &Stream{Conversation: true, Emit: func(kind, value string) {
		if kind == "notice" {
			notices = append(notices, value)
		}
	}}
	first := &Task{profile: profile, Account: "main", model: "anthropic/claude-test", Usage: &Usage{}, stream: s}
	if err := first.hold(s, true, home, ""); err != nil {
		t.Fatal(err)
	}
	first.settle(false, nil)
	lease, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	// run resumes the conversation with a CLI that runs script, and gives
	// the turn's answer and the CLI run's own error.
	run := func(script string, timeout time.Duration, stop bool) (error, error) {
		t.Helper()
		if err := os.WriteFile(cli, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		task := &Task{profile: profile, Account: "main", model: "anthropic/claude-test", Usage: &Usage{}, stream: s, timeout: timeout}
		if err := task.hold(s, true, home, ""); err != nil || !task.resume {
			t.Fatal("did not resume", err)
		}
		var own error
		task.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			out, err := task.runClaude(ctx, lease, []byte(`{"role":"r","request":{"prompt":"p"}}`), nil)
			own = err
			return out, err
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := filepath.Join(task.conv.dir, "started")
		os.Remove(started)
		if stop {
			// Stop the turn once the CLI has started, as Ctrl-C does.
			go func() {
				for _, err := os.Stat(started); err != nil && ctx.Err() == nil; _, err = os.Stat(started) {
					time.Sleep(10 * time.Millisecond)
				}
				cancel()
			}()
		}
		_, err := task.Run(ctx, lease)
		return err, own
	}
	held := s.held
	// The CLI marks its start in its TMPDIR, the conversation's folder,
	// and waits far past the test's stop.
	const waits = `: > "$TMPDIR/started"; exec sleep 30`
	for _, stop := range []struct {
		timeout time.Duration
		answer  string
	}{{0, "interrupted"}, {200 * time.Millisecond, "timeout"}} {
		err, own := run(waits, stop.timeout, stop.timeout == 0)
		if err == nil || err.Error() != stop.answer || CauseOf(own) == nil || CauseOf(own).Reason == "conversation_lost" {
			t.Fatal("a stopped turn lost the conversation", stop.answer, err, own)
		}
		if s.held != held || len(notices) != 0 {
			t.Fatal("a stopped turn dropped the conversation", notices)
		}
	}
	if err, _ := run("exit 1", 0, false); err == nil || err.Error() != "driver_failed" || CauseOf(err).Reason != "conversation_lost" ||
		s.held != nil || len(notices) != 1 || !strings.HasPrefix(notices[0], "conversation lost: ") {
		t.Fatal("a CLI that could not resume kept the conversation", err, notices)
	}
}

// Verifies: S1.13.2.
func TestExactReplay(t *testing.T) {
	body := strings.Repeat("α\n", 1024)
	s := Stream{history: []exchange{
		{Prompt: "small", Answer: json.RawMessage(`"first"`)},
		{Prompt: body, Answer: json.RawMessage(`{"value":1}`)},
		{Prompt: body + "!", Answer: json.RawMessage(`"different"`)},
		{Prompt: body, Answer: json.RawMessage(`{"value":2}`)},
		{Prompt: body, Answer: json.RawMessage(`"third"`)},
	}}
	original, _ := json.Marshal(s.history)
	packed, saved := s.replay(true)
	if saved < 1024 || saved+len(packed) != len(original) || strings.Count(packed, referenceGuide) != 1 {
		t.Fatal(saved)
	}
	var turns []exchange
	if err := json.Unmarshal([]byte(packed), &turns); err != nil {
		t.Fatal(err)
	}
	if len(turns) != 5 || turns[3].PromptRef != 2 || turns[4].PromptRef != 2 {
		t.Fatal("wrong reference")
	}
	for i, turn := range turns {
		if turn.PromptRef != 0 {
			turns[i].Prompt = turns[turn.PromptRef-1].Prompt
			turns[i].PromptRef = 0
			turns[i].RefGuide = ""
		}
	}
	if restored, _ := json.Marshal(turns); string(restored) != string(original) {
		t.Fatal("lost prompt or answer")
	}
	if direct, n := s.replay(false); direct != string(original) || n != 0 {
		t.Fatal("mutated history or direct replay")
	}
	s.history = s.history[2:]
	if after, _ := s.replay(true); strings.Count(after, `"prompt_ref":2`) != 1 {
		t.Fatal("stale reference after eviction")
	}
	s.history = s.history[:2]
	if _, n := s.replay(true); n != 0 {
		t.Fatal("near duplicates were merged")
	}
}

// A shorter replay is not a win if it makes an already reusable prefix cold.
// Compare the shared bytes of consecutive history payloads, including when
// references first appear and when the next unrelated turn is appended.
// Verifies: S1.13.2.
func TestReplayCachePrefix(t *testing.T) {
	s := Stream{}
	long := strings.Repeat("sample-\"log\"\n", 350)
	var previousFull, previousPacked string
	for i, prompt := range []string{"first", long, "second", long, "next", long} {
		s.history = append(s.history, exchange{Prompt: prompt, Answer: json.RawMessage(`"ok"`)})
		full, _ := s.replay(false)
		packed, saved := s.replay(true)
		if i >= 3 && saved == 0 {
			t.Fatal("missed duplicate")
		}
		if i > 0 {
			// Only the array terminator moves when a new exchange is appended.
			old := strings.TrimSuffix(previousPacked, "]")
			if !strings.HasPrefix(packed, old) {
				t.Fatalf("invalidated earlier history at turn %d", i+1)
			}
			// The new, uncached suffix must not grow on a compaction turn.
			if len(packed)-len(old) > len(full)-(len(previousFull)-1) {
				t.Fatal("larger suffix")
			}
		}
		previousFull, previousPacked = full, packed
	}
}
