package cli

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"manager/internal/driver"
	"manager/runtime"
)

// testTheme draws on two buffers, 40 columns wide, at a clock the test
// moves, with no status line.
func testTheme() (th *theme, out, err *bytes.Buffer, move func(time.Duration)) {
	out, err = &bytes.Buffer{}, &bytes.Buffer{}
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	th = &theme{out: out, err: err, width: func() int { return 40 }, now: func() time.Time { return at }}
	return th, out, err, func(d time.Duration) { at = at.Add(d) }
}

// answered is the result of a turn that answered text.
func answered(text string) sessionEvent {
	data, _ := json.Marshal(text)
	return sessionEvent{Type: "result", TaskResponse: runtime.TaskResponse{Status: "succeeded", Result: data}}
}

// The theme only on a terminal: standard output and standard error both
// terminals, NO_COLOR unset or empty, TERM not dumb, and neither --json nor
// --plain. Every other case keeps the plain output.
// Verifies: S1.13.1.
func TestThemed(t *testing.T) {
	both := func(int) bool { return true }
	for _, tc := range []struct {
		o        options
		terminal func(int) bool
		env      map[string]string
		want     bool
	}{
		{options{}, both, map[string]string{"TERM": "xterm-256color"}, true},
		{options{}, both, map[string]string{"NO_COLOR": ""}, true},
		{options{}, func(fd int) bool { return fd == 2 }, nil, false},
		{options{}, func(fd int) bool { return fd == 1 }, nil, false},
		{options{}, both, map[string]string{"NO_COLOR": "1"}, false},
		{options{}, both, map[string]string{"TERM": "dumb"}, false},
		{options{plain: true}, both, nil, false},
		{options{json: true}, both, nil, false},
	} {
		if got := themed(tc.o, tc.terminal, func(name string) string { return tc.env[name] }); got != tc.want {
			t.Errorf("%+v %v: got %v", tc.o, tc.env, got)
		}
	}
}

// A shell command that ends well shows as one dim line: the accent $, its
// first line, how many more lines it had, a green check and the time it
// took. The shell's tool name does not show. The streamed answer follows
// an accent bullet, and a dim footer and a blank line end the turn.
// Verifies: S1.13.1.
func TestThemeCommand(t *testing.T) {
	th, out, err, move := testTheme()
	for _, e := range []sessionEvent{{Type: "started"}, {Type: "record"}, {Type: "tool", Tool: "manager.shell"},
		{Type: "command", Text: "go test ./...\ngo vet ./..."}} {
		th.event(e)
	}
	move(1234 * time.Millisecond)
	for _, e := range []sessionEvent{{Type: "exit", Text: "exit 0"}, {Type: "tool", Tool: "manager.list"}, {Type: "delta", Text: "All tests "},
		{Type: "delta", Text: "pass.\nDone."}, {Type: "meter", Text: "Manager meter: 1 model call, 3s elapsed"},
		{Type: "footer", Text: "1 call · 3.7K tokens, 46% cached · 3s"}, answered("All tests pass.\nDone.")} {
		th.event(e)
	}
	if got, want := err.String(), "\x1b[35m$\x1b[0m \x1b[2mgo test ./... (+1 line)\x1b[0m  \x1b[32m✓\x1b[0m \x1b[2m1.2s\x1b[0m\n"+
		"\x1b[35m•\x1b[0m \x1b[2mmanager.list\x1b[0m\n"+
		"\x1b[2m1 call · 3.7K tokens, 46% cached · 3s\x1b[0m\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	if got, want := out.String(), "\x1b[35m●\x1b[0m All tests pass.\n  Done.\n"; got != want {
		t.Errorf("stdout:\n got %q\nwant %q", got, want)
	}
}

// A command that fails shows a red cross with its exit status, a failed
// call with its failure, and a command the turn's end stopped with
// stopped. A command's line is cut to the width, its outcome never.
// Verifies: S1.13.1.
func TestThemeFailedCommand(t *testing.T) {
	th, out, err, _ := testTheme()
	for _, e := range []sessionEvent{{Type: "record"}, {Type: "command", Text: "exit 3"}, {Type: "exit", Text: "exit 3"},
		{Type: "command", Text: "find / -name '*.go' -newer go.mod -print"}, {Type: "exit", Text: "exit stopped"},
		{Type: "command", Text: "make\x1b[2K"}, {Type: "exit", Text: "failed: host shell stopped or command limit exceeded"},
		{Type: "command", Text: "sleep 600"}, answered("")} {
		th.event(e)
	}
	if got, want := err.String(), "\x1b[35m$\x1b[0m \x1b[2mexit 3\x1b[0m  \x1b[31m✗ exit 3\x1b[0m\n"+
		"\x1b[35m$\x1b[0m \x1b[2mfind / -name '*.go' -newer…\x1b[0m  \x1b[31m✗ stopped\x1b[0m\n"+
		"\x1b[35m$\x1b[0m \x1b[2mmake\\x1b[2K\x1b[0m  \x1b[31m✗ host shell stopped or command limit exceeded\x1b[0m\n"+
		"\x1b[35m$\x1b[0m \x1b[2msleep 600\x1b[0m  \x1b[31m✗ stopped\x1b[0m\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	if out.Len() != 0 {
		t.Errorf("stdout %q", out)
	}
}

// A refusal shows its first line red and what to do instead in the
// default face. A notice that the conversation was lost shows amber.
// Verifies: S1.13.1.
func TestThemeRefusal(t *testing.T) {
	th, _, err, _ := testTheme()
	th.event(sessionEvent{Type: "result", TaskResponse: runtime.TaskResponse{Status: "refused", Error: "host_shell_refused", Cause: &driver.Cause{Reason: "foreground"}}})
	th.event(sessionEvent{Type: "notice", Text: "conversation lost: the Claude CLI could not continue it\x1b[2K"})
	th.event(sessionEvent{Type: "result", TaskResponse: runtime.TaskResponse{Status: "failed", Error: "driver_failed"}})
	if got, want := err.String(), "\x1b[31m✗ host_shell_refused cause=foreground\x1b[0m\n"+
		"talk to it in manager session ACTOR on your own terminal, without --json, --detach or --resume\n\n"+
		"\x1b[33mconversation lost: the Claude CLI could not continue it\\x1b[2K\x1b[0m\n"+
		"\x1b[31m✗ driver_failed\x1b[0m\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
}

// The answer's Markdown renders a line at a time as it streams: headings
// and **bold** bold, `code` and fenced blocks dim, the fences not shown,
// list bullets kept, and the rest as it came, its escapes made visible.
// An answer that did not stream prints whole, the same way.
// Verifies: S1.13.1.
func TestThemeMarkdown(t *testing.T) {
	th, out, _, _ := testTheme()
	text := "## Plan\nRun `go test` and **check** it.\n\n```go\nfmt.Println(\"**x**\")\n```\n- one\n* two *stars*, an unpaired ** and \x1b[31m\n1. #tag"
	for _, part := range []string{text[:9], text[9:30], text[30:]} {
		th.event(sessionEvent{Type: "delta", Text: part})
	}
	th.event(answered(text))
	want := "\x1b[35m●\x1b[0m \x1b[1mPlan\x1b[0m\n" +
		"  Run \x1b[2mgo test\x1b[0m and \x1b[1mcheck\x1b[0m it.\n" +
		"\n" +
		"  \x1b[2mfmt.Println(\"**x**\")\x1b[0m\n" +
		"  - one\n" +
		"  * two *stars*, an unpaired ** and \\x1b[31m\n" +
		"  1. #tag\n"
	if got := out.String(); got != want {
		t.Errorf("streamed:\n got %q\nwant %q", got, want)
	}
	th, out, _, _ = testTheme()
	th.event(answered(text))
	if got := out.String(); got != want {
		t.Errorf("whole:\n got %q\nwant %q", got, want)
	}
}

// A turn that Ctrl-C ended before its result still shows the answer's
// last line and its running command, stopped.
// Verifies: S1.13.1.
func TestThemeInterrupted(t *testing.T) {
	th, out, err, _ := testTheme()
	th.begin()
	th.event(sessionEvent{Type: "delta", Text: "Let me look"})
	th.event(sessionEvent{Type: "command", Text: "sleep 600"})
	th.end()
	if got, want := out.String(), "\x1b[35m●\x1b[0m Let me look\n"; got != want {
		t.Errorf("stdout:\n got %q\nwant %q", got, want)
	}
	if got, want := err.String(), "\x1b[35m$\x1b[0m \x1b[2msleep 600\x1b[0m  \x1b[31m✗ stopped\x1b[0m\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
}

// While a turn works one dim status line on standard error says what it
// does and for how long, redrawn in place and cleared before any other
// line.
// Verifies: S1.13.1.
func TestThemeStatus(t *testing.T) {
	th, _, err, move := testTheme()
	th.live = true
	th.begin()
	move(2 * time.Second)
	th.event(sessionEvent{Type: "command", Text: "sleep 3\necho done"})
	move(3 * time.Second)
	th.event(sessionEvent{Type: "exit", Text: "exit 0"})
	th.event(sessionEvent{Type: "delta", Text: "Do"})
	th.event(answered("Do"))
	th.end()
	if got, want := err.String(), "\r\x1b[2K\x1b[2mthinking · 0s\x1b[0m"+
		"\r\x1b[2K\x1b[2m$ sleep 3 · 0s\x1b[0m"+
		"\r\x1b[2K\x1b[35m$\x1b[0m \x1b[2msleep 3 (+1 line)\x1b[0m  \x1b[32m✓\x1b[0m \x1b[2m3.0s\x1b[0m\n"+
		"\r\x1b[2K\x1b[2mthinking · 5s\x1b[0m"+
		"\r\x1b[2K\x1b[2mwriting · 5s\x1b[0m"+
		"\r\x1b[2K\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
}
