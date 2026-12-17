package direct

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestLiveShellChoice(t *testing.T) {
	for _, s := range []string{"", "\n", "no\n", "y", "allow\n"} {
		if (&preferences{}).chooseShell(strings.NewReader(s), io.Discard, "here", "base", "key", "id") {
			t.Fatal("implicit grant", s)
		}
	}
	if !(&preferences{}).chooseShell(strings.NewReader("yes\n"), io.Discard, "here", "base", "key", "id") {
		t.Fatal("explicit grant rejected")
	}
	for _, args := range [][]string{{"--shell", "--chat-only"}, {"--shell", "-repo", ".", "-branch", "main"}} {
		if err := Run(args); err == nil {
			t.Fatal("conflicting grants")
		}
	}
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := openSession("local-shell", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	h := &harness.Harness{Context: harness.Context{{Prompt: "work", Answer: "done"}}}
	if err = s.bind(h, "base", "key", "model"); err != nil {
		t.Fatal(err)
	}
	if err = s.save(h); err != nil {
		t.Fatal(err)
	}
	if _, err := openSession("", "", "", true); err == nil || !strings.Contains(err.Error(), "no saved") {
		t.Fatal("chat and live shared a scope", err)
	}
}

// Verifies: S2.7.6.
func TestLiveDirectory(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		var cwd string
		if dirty {
			cwd = fixtureRepo(t)
		} else {
			cwd = t.TempDir()
		}
		for name, text := range map[string]string{"note": "unsaved work", "transcript.json": "user file"} {
			if err := os.WriteFile(filepath.Join(cwd, name), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("MANAGER_API_KEY", "not-for-the-shell")
		t.Setenv("KB_API_KEY_OPENAI", "not-for-the-shell")
		t.Setenv("BASH_ENV", filepath.Join(cwd, "note"))
		c := conversation{Harness: &harness.Harness{Boundaries: harness.Boundaries{AllowCompact: true}}, prompt: "work"}
		c.Model = func(_ context.Context, r harness.Request) (harness.Decision, error) {
			if !slices.Contains(r.Tools, "shell") || !strings.Contains(r.Signals[0], "Local Bash") {
				t.Fatal("not a live shell")
			}
			if len(r.Results) == 0 {
				return harness.Decision{Call: &harness.Call{ID: "id", Name: "shell", Input: `test -z "$MANAGER_API_KEY$KB_API_KEY_OPENAI$BASH_ENV" && test -f "$MANAGER_TRANSCRIPT" && printf '{"items":[],"note":"live"}' > "$MANAGER_TRANSCRIPT" && cat note && printf ' edited' >> note && echo new > created`}}, nil
			}
			if !strings.HasPrefix(r.Results[0].Output, "exit=0\nunsaved work") || r.Note != "live" {
				t.Fatal(r)
			}
			return harness.Decision{Answer: "done"}, nil
		}
		if err := c.local(t.Context(), cwd, strings.NewReader(""), io.Discard); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"note": "unsaved work edited", "created": "new\n", "transcript.json": "user file"} {
			if got, err := os.ReadFile(filepath.Join(cwd, name)); err != nil || string(got) != want {
				t.Fatal(name, string(got), err)
			}
		}
	}
}

// Verifies: S2.7.6.
func TestLocalCommand(t *testing.T) {
	cwd := t.TempDir()
	got, err := localCommand(t.Context(), cwd, "", `printf 'out'; printf 'err' >&2; exit 7`)
	if err != nil || got != "exit=7\nouterr" {
		t.Fatal(got, err)
	}
	got, err = localCommand(t.Context(), cwd, "", `head -c 100000 /dev/zero | tr '\000' x; exit 3`)
	if err != nil || len(got) > 66000 || !strings.HasPrefix(got, "exit=3") || !strings.Contains(got, "[output truncated]") {
		t.Fatal(len(got), err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = localCommand(ctx, cwd, "", "sleep 30 & wait")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatal("cancel failed", err)
	}
}
