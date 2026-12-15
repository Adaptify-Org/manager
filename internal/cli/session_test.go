package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/project"
	"manager/runtime"
)

// arrived waits until in holds n lines that no one has taken, for at most
// five seconds, far more than its reader needs to take a line from a pipe.
func arrived(t *testing.T, in *input, n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		in.mu.Lock()
		held := len(in.lines) + len(in.answers)
		in.mu.Unlock()
		if held == n {
			return
		}
	}
	t.Fatal("expected", n, "lines held")
}

// A line of standard input belongs to what is on screen when it arrives. A
// line typed ahead stays the conversation's though a permission prompt
// starts before the conversation takes it, a line that arrives while the
// prompt is on screen answers it, a line that came for a prompt withdrawn
// before it was read goes with the prompt, and once the prompt has gone
// the next line is the conversation's again.
// Verifies: S1.13.1.
func TestInputOwner(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	in := newInput()
	go in.read(r, true)
	ctx := t.Context()
	io.WriteString(w, "typed ahead\n")
	arrived(t, in, 1)
	in.ask()
	io.WriteString(w, "once ABCDEF\n")
	arrived(t, in, 2)
	if line, ok := in.answer(ctx); !ok || string(line) != "once ABCDEF" {
		t.Fatalf("the prompt got %q", line)
	}
	in.withdraw()
	if line, ok := in.line(ctx); !ok || string(line) != "typed ahead" {
		t.Fatalf("the conversation got %q", line)
	}
	// Ctrl-C ends the turn while its prompt is on screen; the answer
	// arrives after that, before the prompt is withdrawn.
	in.ask()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	io.WriteString(w, "run ABCDEF\n")
	arrived(t, in, 1)
	if line, ok := in.answer(cancelled); ok {
		t.Fatalf("a cancelled prompt took %q", line)
	}
	in.withdraw()
	io.WriteString(w, "next prompt\n")
	if line, ok := in.line(ctx); !ok || string(line) != "next prompt" {
		t.Fatalf("the conversation got %q", line)
	}
	w.Close()
	if line, ok := in.line(ctx); ok || in.failure() != nil {
		t.Fatalf("after the end of input: %q %v", line, in.failure())
	}
}

// No permission prompt starts for a turn that Ctrl-C has cancelled. Its
// request, still pending while the engine ends, expires with the turn, and
// a line typed ahead stays the conversation's.
// Verifies: S1.13.1.
func TestNoPromptAfterCancel(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	in := newInput()
	go in.read(r, true)
	io.WriteString(w, "typed ahead\n")
	arrived(t, in, 1)
	shown, screen, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = screen
	defer func() { os.Stderr = stderr }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	invoke := func(ctx context.Context, sink eventSink) error {
		started := sessionEvent{Type: "started"}
		started.ProcessID = "P1"
		if err := sink(started); err != nil {
			return err
		}
		cancel()
		// The engine takes a while to end after its SIGTERM: here long
		// enough for the 250 ms check of pending requests to come twice.
		time.Sleep(600 * time.Millisecond)
		return ctx.Err()
	}
	pending := func() []runtime.Permission {
		return []runtime.Permission{{ID: "ABCDEF234567", Process: "P1", State: "pending", Actor: "asker", Tool: "manager.read"}}
	}
	permissionTurn(ctx, project.Project{Name: "one"}, in, true, pending, invoke, func(sessionEvent) error { return nil }, nil)
	os.Stderr = stderr
	screen.Close()
	if got, _ := io.ReadAll(shown); strings.Contains(string(got), "Manager permission") {
		t.Fatalf("a prompt started for a cancelled turn: %q", got)
	}
	if line, ok := in.line(t.Context()); !ok || string(line) != "typed ahead" {
		t.Fatalf("the conversation got %q", line)
	}
}

// Text from a run or a model reaches the operator's terminal only in
// visible form: an escape sequence that would erase its line, a carriage
// return, a C1 control, a direction override, a line or paragraph
// separator and a byte that is not UTF-8 all show as escapes, a backslash
// shows doubled so a typed \x1b differs from an escaped ESC, and other
// text stays as it is.
// Verifies: S1.13.1.
func TestVisible(t *testing.T) {
	// u writes the escape of a code point above 0xff.
	u := func(code, rest string) string { return `\u` + code + rest }
	for in, want := range map[string]string{
		"echo hi\x1b[2K\r$ ls":             `echo hi\x1b[2K\x0d$ ls`,
		"tab\there\x7f":                    `tab\x09here\x7f`,
		"c1 \xc2\x9b2K":                    "c1 " + u("009b", "2K"),
		"rtl \xe2\x80\xaeobil":             "rtl " + u("202e", "obil"),
		"line\xe2\x80\xa8para\xe2\x80\xa9": "line" + u("2028", "para") + u("2029", ""),
		"bad \xff byte":                    `bad \xff byte`,
		`typed \x1b, real ` + "\x1b":       `typed \\x1b, real \x1b`,
		"plain ünïcode – ok":               "plain ünïcode – ok",
	} {
		if got := visible(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	if got := commandLine("printf ok\x1b[1A\x1b[2K\nsecond\n"); got != `$ printf ok\x1b[1A\x1b[2K (+1 more line)` {
		t.Error(got)
	}
}

// The permission prompt is what the operator reads before typing a code,
// so every field shows in visible form: a path the model chose with an
// escape sequence in it can neither clear the screen nor rewrite the
// prompt, and the preview of the private file keeps its lines.
// Verifies: S1.13.1.
func TestPermissionPrompt(t *testing.T) {
	q := runtime.Permission{ID: "ABCDEF234567", Actor: "asker", Tool: "manager.read", Volume: "blue",
		Target: "/workspace/\x1b[2J\x1b[Hok\rREADME.md", Reason: "review\x1b[8m"}
	want := "\nManager permission ABCDEF234567\none  asker → blue:/workspace/\\x1b[2J\\x1b[Hok\\x0dREADME.md  manager.read (review\\x1b[8m)\n" +
		"The file contents will be sent to the model.\nType once ABCDEF, run ABCDEF, always ABCDEF, or Enter to deny > "
	if got := permissionPrompt(project.Project{Name: "one"}, q, "ABCDEF"); got != want {
		t.Fatalf("%q", got)
	}
	if got := visibleLines("version: 1\n  \"a\x1b[2Jb\"\n"); got != "version: 1\n  \"a\\x1b[2Jb\"\n" {
		t.Fatalf("%q", got)
	}
	// A teammate answering the session's message names itself and its
	// thread, if the message named one.
	q.Actor, q.Thread, q.Parent = "coder", "fix-\x1b[2J", "lead-process"
	if got := permissionPrompt(project.Project{Name: "one"}, q, "ABCDEF"); !strings.Contains(got, "\nAsked by coder, which answers a message this session sent on thread fix-\\x1b[2J.\n") {
		t.Fatalf("%q", got)
	}
	q.Thread = ""
	if got := permissionPrompt(project.Project{Name: "one"}, q, "ABCDEF"); !strings.Contains(got, "\nAsked by coder, which answers a message this session sent.\n") {
		t.Fatalf("%q", got)
	}
}

// A host shell's command gets no MANAGER_HOME, so the words that run this
// Manager on the session's project carry it, quoted, beside this
// executable and the project's flag as the session named it.
// Verifies: S1.21.5.
func TestManagerWords(t *testing.T) {
	t.Setenv("MANAGER_HOME", "/home/o'p/.manager")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prefix := `MANAGER_HOME='/home/o'\''p/.manager' ` + shellWord(exe) + " "
	for _, c := range []struct {
		o    options
		want string
	}{
		{options{name: "team"}, "-p 'team'"},
		{options{legacy: true}, "--legacy"},
		{options{file: "/srv/team/compose.yaml"}, "-f '/srv/team/compose.yaml'"},
	} {
		if got := c.o.managerWords(); got != prefix+c.want {
			t.Errorf("got %q, want %q", got, prefix+c.want)
		}
	}
}

// The words run in a POSIX shell give the executable exactly the home,
// project and arguments, whatever a space, apostrophe, double quote,
// dollar sign or backtick in them.
// Verifies: S1.21.5.
func TestManagerWordsShell(t *testing.T) {
	const odd = " o'p\"q$HOME`id`"
	dir := t.TempDir()
	home, bin, files := filepath.Join(dir, "home"+odd), filepath.Join(dir, "bin"+odd), filepath.Join(dir, "files"+odd)
	for _, d := range []string{home, bin, files} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(bin, "manager"+odd)
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done\nprintf 'MANAGER_HOME=%s\\n' \"$MANAGER_HOME\"\n"
	if err := os.WriteFile(exe, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(files, "compose"+odd+".yaml")
	for _, c := range []struct {
		o    options
		args string
	}{
		{options{name: "team" + odd}, "-p\nteam" + odd + "\n"},
		{options{file: file}, "-f\n" + file + "\n"},
		{options{legacy: true}, "--legacy\n"},
	} {
		words := c.o.words(home, exe)
		cmd := exec.Command("/bin/sh", "-c", words+" candidate C FILE")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "MANAGER_HOME=/elsewhere"}
		out, err := cmd.Output()
		if want := c.args + "candidate\nC\nFILE\nMANAGER_HOME=" + home + "\n"; err != nil || string(out) != want {
			t.Errorf("%s: %v\ngot  %q\nwant %q", words, err, out, want)
		}
	}
}

// A carriage return, a newline or another control character in any part
// of the words leaves no words, never an escaped one.
// Verifies: S1.21.5.
func TestManagerWordsControl(t *testing.T) {
	for _, bad := range []string{"\r", "\n", "\x1b", "\x7f", "\u0085"} {
		forged := "/m" + bad + "Manager: forged"
		for _, c := range []struct {
			o         options
			home, exe string
		}{
			{options{name: "team"}, forged, "/bin/manager"},
			{options{name: "team"}, "/m", forged},
			{options{name: "te" + bad + "am"}, "/m", "/bin/manager"},
			{options{file: forged + "/compose.yaml"}, "/m", "/bin/manager"},
			{options{legacy: true}, forged, "/bin/manager"},
		} {
			if got := c.o.words(c.home, c.exe); got != "" {
				t.Errorf("%q: %q", bad, got)
			}
		}
	}
	if got := (options{name: "team"}).words("/m", "/bin/manager"); got != "MANAGER_HOME='/m' '/bin/manager' -p 'team'" {
		t.Errorf("%q", got)
	}
}
