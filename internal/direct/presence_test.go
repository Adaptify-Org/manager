package direct

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"manager/internal/harness"
)

func TestOpenChatsByLaunchDirectory(t *testing.T) {
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	first, other := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(first, alias); err != nil {
		t.Fatal(err)
	}
	start := func(dir, scope string) *session {
		t.Helper()
		t.Chdir(dir)
		s, err := openSession(scope, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.bind(new(harness.Harness), "endpoint", "fixture-token", "test"); err != nil {
			t.Fatal(err)
		}
		return s
	}
	one := start(first, "local-shell")
	defer one.close()
	two := start(alias, "chatgpt:")
	three := start(other, "claude-code:local-shell")
	defer three.close()
	first, _ = filepath.EvalSymlinks(first)
	other, _ = filepath.EvalSymlinks(other)
	check := func(count int, active bool) {
		t.Helper()
		rows, err := OpenChats()
		if err != nil || len(rows) != count {
			t.Fatal(rows, err)
		}
		for _, r := range rows {
			expected := first
			if r.ID == three.id {
				expected = other
			}
			if r.Directory != expected || !r.TurnKnown || r.InTurn != (r.ID == three.id && active) {
				t.Fatalf("bad presence: %+v", r)
			}
		}
	}
	// An invalid transcript cannot prevent a presence read. No session text or
	// credential appears in the marker, and a count does not require the same scope.
	if err := os.WriteFile(filepath.Join(two.dir, "session.json"), []byte("not a transcript"), 0600); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(two.dir, presenceName)
	b, err := os.ReadFile(name)
	if err != nil || string(b) != "0"+first {
		t.Fatal(string(b), err)
	}
	if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	check(3, false)
	two.close()
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("marker survived clean close", err)
	}
	check(2, false)
	// The bit covers only an actual turn, including a failed one.
	interrupted := errors.New("fixture stop")
	chat := &Chat{c: &conversation{session: three, Harness: &harness.Harness{Model: func(context.Context, harness.Request) (harness.Decision, error) {
		check(2, true)
		return harness.Decision{}, interrupted
	}}}}
	if _, err := chat.Submit(t.Context(), "fixture", nil); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	check(2, false)
}

func TestOpenChatsRejectsStaleAndUnboundMetadata(t *testing.T) {
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	t.Chdir(t.TempDir())
	home, err := launchDirectory()
	if err != nil {
		t.Fatal(err)
	}
	s, err := openSession("", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	// A legacy client can hold the session lock after another owner crashed.
	// Previously recorded activity isn't evidence of a current turn.
	if err := os.WriteFile(filepath.Join(s.dir, presenceName), []byte("1"+home), 0600); err != nil {
		t.Fatal(err)
	}
	unknown := func() {
		t.Helper()
		rows, err := OpenChats()
		if err != nil || len(rows) != 1 || rows[0] != (SessionPresence{ID: s.id, Directory: home}) {
			t.Fatal(rows, err)
		}
	}
	unknown()
	s.showPresence()
	if s.presence == nil {
		t.Fatal("missing presence")
	}
	if _, err := s.presence.WriteAt([]byte("1/elsewhere"), 0); err != nil {
		t.Fatal(err)
	}
	unknown()
	if err := os.Chmod(filepath.Join(s.dir, "lock"), 0644); err != nil {
		t.Fatal(err)
	}
	if rows, err := OpenChats(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	for _, scope := range []string{sessionScope(home, "actor:a:local-shell", ""), sessionScope(home, "repo", "main")} {
		if personalScope(scope, home) {
			t.Fatal("exposed a non-personal workspace")
		}
	}
}
