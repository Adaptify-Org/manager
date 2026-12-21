package direct

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

func TestDeskResumeAndReplace(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("MANAGER_DESK", filepath.Join(cwd, "not-the-desk"))
	_, calls := testEngine(t, func(n int, body string) string {
		if !strings.Contains(body, "MANAGER_DESK") {
			t.Error("missing desk orientation")
		}
		switch n {
		case 1:
			return batch(`printf '%s' 'original' > "$MANAGER_DESK"`, `test "$(cat "$MANAGER_DESK")" = original && printf '%s%s' changed -finding > "$MANAGER_DESK"`)
		case 2:
			if !strings.Contains(body, "Desk update staged") {
				t.Error("not staged")
			}
		case 3:
			// The stale copy is refreshed once, after the saved exchanges.
			if strings.Count(body, "changed-finding") != 1 || !strings.Contains(body, "working_desk") || strings.Index(body, "changed-finding") < strings.Index(body, "Desk update staged") {
				t.Error("desk not at the tail of the request")
			}
			return batch(`cat "$MANAGER_DESK"`, `: > "$MANAGER_DESK"`, `printf 'archived=%s' "$(grep -c '"prompt":"start"' "$MANAGER_ARCHIVE")"; echo x >> "$MANAGER_ARCHIVE" || echo read-only`)
		case 4:
			if !strings.Contains(body, "changed-finding") {
				t.Error("no persisted desk")
			}
			if !strings.Contains(body, "archived=1") || !strings.Contains(body, "read-only") {
				t.Error("no searchable archive")
			}
		}
		return doneReply
	})
	for _, tc := range []struct {
		args []string
		want string
	}{{[]string{"--shell", "-p", "start"}, "changed-finding"}, {[]string{"--shell", "-c", "-p", "continue"}, ""}} {
		if err := Run(tc.args); err != nil {
			t.Fatal(err)
		}
		s, err := openSession("local-shell", "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		s.close()
		if s.saved.Engine.Desk != tc.want {
			t.Fatalf("desk %q want %q", s.saved.Engine.Desk, tc.want)
		}
	}
	if calls.Load() != 4 {
		t.Fatal("extra requests")
	}
	if _, err := os.Stat(filepath.Join(cwd, "not-the-desk")); !os.IsNotExist(err) {
		t.Fatal("ambient path used")
	}
}

func TestDeskRejectedWrites(t *testing.T) {
	cwd := t.TempDir()
	t.Setenv("MANAGER_DESK", "inherited")
	if out, err := localCommand(t.Context(), cwd, "", `test -z "${MANAGER_DESK-}"`); err != nil || !strings.HasPrefix(out, "exit=0") {
		t.Fatal(out, err)
	}
	note := "keep"
	ctx := context.WithValue(t.Context(), deskKey{}, &note)
	for _, script := range []string{`echo overwrite > "$MANAGER_DESK"; exit 1`, `printf '%8193s' x > "$MANAGER_DESK"`, `printf '\377' > "$MANAGER_DESK"`, `printf '\0' > "$MANAGER_DESK"`, `rm "$MANAGER_DESK"; ln -s /etc/hosts "$MANAGER_DESK"`, `rm "$MANAGER_DESK"; mkfifo "$MANAGER_DESK"`} {
		out, err := localCommand(ctx, cwd, "", script)
		if err != nil || note != "keep" || !strings.HasPrefix(out, "exit=1\n") && !strings.Contains(out, "Desk unchanged") {
			t.Fatal(out, err, note)
		}
	}
}

func TestDeskRollbackAndSnapshot(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	c, _ := testEngine(t, func(i int, body string) string {
		if i == 1 {
			return batch(`echo abandoned > "$MANAGER_DESK"`)
		}
		if !strings.Contains(body, "Desk update staged") {
			t.Error("no edit to roll back")
		}
		return `{"choices":[]}`
	})
	c.engine.state.Desk = "prior"
	c.prompt = "task"
	if err := c.local(t.Context(), cwd, strings.NewReader(""), io.Discard); err == nil || c.engine.state.Desk != "prior" {
		t.Fatal(err, c.engine.state.Desk)
	}
	chat := &Chat{c: c}
	view := chat.Inspection()
	c.engine.state.Desk = "other"
	if text, err := view.Read("/desk"); err != nil || !strings.Contains(text, "prior") || strings.Contains(text, "other") {
		t.Fatal(text, err)
	}
	c.Boundaries.AllowCompact = false
	if _, ok := chat.Desk(); ok {
		t.Fatal("desk despite disabled context editing")
	}
}

func TestDeskBoardIsolation(t *testing.T) {
	c, _ := testEngine(t, func(i int, body string) string {
		if strings.Contains(body, "MANAGER_DESK") || strings.Contains(body, "private note") {
			t.Error("desk exposed")
		}
		if i == 1 {
			return batch("true")
		}
		return doneReply
	})
	c.live = true
	c.engine.state.Desk = "private note"
	c.messaging = &ActorMessaging{Actor: "a"}
	c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
		if ctx.Value(deskKey{}) != nil {
			t.Fatal("desk granted")
		}
		return "exit=0\n", nil
	}}
	ctx := context.WithValue(t.Context(), boardEventKey{}, boardEvent{shell: true})
	if _, err := c.submitEngine(ctx, "board"); err != nil || c.engine.state.Desk != "private note" {
		t.Fatal(err)
	}
}
