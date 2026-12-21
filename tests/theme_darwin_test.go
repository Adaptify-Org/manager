package tests

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"manager/internal/testenv"
)

// A text session draws its theme only when standard output and standard
// error are both terminals: each command as one line with its outcome, the
// answer's Markdown rendered after an accent bullet, a dim footer, and a
// notice that the conversation was lost amber, its failure red.
// Without a terminal, and on one with NO_COLOR, with TERM=dumb or with
// --plain, its output is the plain one, byte for byte, the terminal's line
// ends aside.
// Verifies: S1.13.1.
func TestSessionTheme(t *testing.T) {
	testenv.NeedUserName(t)
	s, _, _, folder, env := hostSandbox(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	session := func(t *testing.T, terminal bool, extra []string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := talk(ctx, s, folder, append(slices.Clone(env), extra...), &out, args...)
		// The first turn's conversation is lost after its answer, so the
		// second cannot continue it.
		cmd.Stdin = strings.NewReader("host fixture theme turn forget\nhost fixture turn\n")
		if !terminal {
			if err := cmd.Run(); err != nil {
				t.Fatal(err, out.String())
			}
			return out.String()
		}
		keys, tty := pseudoTerminal(t)
		cmd.Stdout, cmd.Stderr = tty, tty
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		tty.Close()
		// The terminal's end reads all the session wrote, until its last
		// writer has gone.
		screen, _ := io.ReadAll(keys)
		if err := cmd.Wait(); err != nil {
			t.Fatal(err, string(screen))
		}
		return string(screen)
	}
	// The meter's numbers, a command's time and the turn's are the run's own.
	meter := regexp.MustCompile(`Manager meter: [^\r\n]*`)
	plain := meter.ReplaceAllString(session(t, false, nil), "Manager meter: M")
	lost := "conversation lost: the Claude CLI could not continue it; your next turn starts a new conversation, so repeat what it needs to know"
	if want := "manager.shell\n$ echo hi\nexit 0\n$ exit 3\nexit 3\n## Done\nRan `echo hi` and **one** failure.\n```\nexit 3\n```\n- checked\nManager meter: M\n" +
		lost + "\ndriver_failed\nManager meter: M\n"; plain != want {
		t.Fatalf("plain output\n got %q\nwant %q", plain, want)
	}
	// Its own subtest, as it needs a pseudo terminal; session opens one.
	t.Run("terminal", func(t *testing.T) {
		testenv.NeedTerminal(t)
		for _, way := range []struct {
			env  []string
			args []string
		}{{[]string{"TERM=xterm-256color", "NO_COLOR=1"}, nil}, {[]string{"TERM=dumb"}, nil}, {[]string{"TERM=xterm-256color"}, []string{"--plain"}}} {
			if got := meter.ReplaceAllString(session(t, true, way.env, way.args...), "Manager meter: M"); got != strings.ReplaceAll(plain, "\n", "\r\n") {
				t.Errorf("%v %v: got %q", way.env, way.args, got)
			}
		}
		screen := session(t, true, []string{"TERM=xterm-256color"})
		status := regexp.MustCompile("\r\x1b\\[2K(\x1b\\[2m(thinking · |writing · |\\$ )[^\x1b]*\x1b\\[0m)?")
		footer := regexp.MustCompile("\x1b\\[2m(\\d+ calls? · [^\x1b]*)?\\d+s\x1b\\[0m")
		took := regexp.MustCompile(`\d+\.\ds`)
		drawn := took.ReplaceAllString(footer.ReplaceAllString(status.ReplaceAllString(screen, ""), "\x1b[2mFOOTER\x1b[0m"), "N.Ns")
		if want := "\x1b[35m$\x1b[0m \x1b[2mecho hi\x1b[0m  \x1b[32m✓\x1b[0m \x1b[2mN.Ns\x1b[0m\r\n" +
			"\x1b[35m$\x1b[0m \x1b[2mexit 3\x1b[0m  \x1b[31m✗ exit 3\x1b[0m\r\n" +
			"\x1b[35m●\x1b[0m \x1b[1mDone\x1b[0m\r\n" +
			"  Ran \x1b[2mecho hi\x1b[0m and \x1b[1mone\x1b[0m failure.\r\n" +
			"  \x1b[2mexit 3\x1b[0m\r\n" +
			"  - checked\r\n" +
			"\x1b[2mFOOTER\x1b[0m\r\n\r\n" +
			"\x1b[33m" + lost + "\x1b[0m\r\n" +
			"\x1b[31m✗ driver_failed\x1b[0m\r\n" +
			"\x1b[2mFOOTER\x1b[0m\r\n\r\n"; drawn != want {
			t.Errorf("themed output\n got %q\nwant %q\nfrom %q", drawn, want, screen)
		}
	})
}
