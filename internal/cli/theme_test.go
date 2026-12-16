package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"manager/internal/driver"
	"manager/internal/project"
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

// A turn with replies ends with the lead's dim footer, then the
// teammates' on a dim line of its own.
// Verifies: S1.13.1.
func TestThemeTeammates(t *testing.T) {
	th, out, err, _ := testTheme()
	for _, e := range []sessionEvent{{Type: "started"}, {Type: "delta", Text: "Sent."},
		{Type: "meter", Text: "Manager meter: 2 model calls, 20s elapsed; teammates: 1 reply, 15 tokens, cost unknown"},
		{Type: "footer", Text: "2 calls · context 4K · 7.9K tokens, 39% cached · est $0.0476 · 20s\nteammates: 3 replies · at least 46.2K tokens · est at least $0.1555 for 3 of 6"},
		answered("Sent.")} {
		th.event(e)
	}
	if got, want := err.String(), "\x1b[2m2 calls · context 4K · 7.9K tokens, 39% cached · est $0.0476 · 20s\x1b[0m\n"+
		"\x1b[2mteammates: 3 replies · at least 46.2K tokens · est at least $0.1555 for 3 of 6\x1b[0m\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	if got, want := out.String(), "\x1b[35m●\x1b[0m Sent.\n"; got != want {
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
		"\x1b[35m$\x1b[0m \x1b[2mmake\x1b[7m^[\x1b[27m[2K\x1b[0m  \x1b[31m✗ host shell stopped or command limit exceeded\x1b[0m\n"+
		"\x1b[35m$\x1b[0m \x1b[2msleep 600\x1b[0m  \x1b[31m✗ stopped\x1b[0m\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	if out.Len() != 0 {
		t.Errorf("stdout %q", out)
	}
}

// Each manager.send call shows one line, not its tool name: the accent
// arrow, the teammate, its thread dim if it named one, then a green check
// with the time it took or a red cross with stopped or the code. A long
// thread is cut to the width, the outcome never. Plain output shows the
// same line unstyled. A reply that read a change shows its candidate after
// the change, by 12 digits as the change.
// Verifies: S1.13.1.
func TestThemeReply(t *testing.T) {
	th, out, err, _ := testTheme()
	const process, change = "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// A candidate is a Git commit, 40 hex digits.
	const candidate = "fedcba9876543210fedcba9876543210fedcba98"
	reply := func(actor, thread, status, code string, ms int64, ids ...string) sessionEvent {
		c := sentReply{Actor: actor, Thread: thread, Status: status, Error: code, MS: ms}
		if len(ids) >= 2 {
			c.Process, c.Change = ids[0], ids[1]
		}
		if len(ids) == 3 {
			c.Candidate = ids[2]
		}
		data, _ := json.Marshal(c)
		return sessionEvent{Type: "reply", Text: string(data)}
	}
	for _, e := range []sessionEvent{{Type: "record"}, {Type: "tool", Tool: "manager.send"}, reply("coder", "one", "succeeded", "", 2100, process, change),
		reply("coder", "two", "stopped", "", 900, process, ""), reply("coder", "", "refused", "message_denied", 0),
		reply("coder", "a-very-long-thread-for-the-copy", "failed", "driver_failed", 0), reply("reviewer", "r", "succeeded", "", 1000, process, change, candidate), answered("")} {
		th.event(e)
	}
	if got, want := err.String(), "\x1b[35m↳\x1b[0m coder \x1b[2mone\x1b[0m  \x1b[32m✓\x1b[0m \x1b[2m2.1s\x1b[0m\x1b[2m  Process "+process+"  change 0123456789ab…\x1b[0m\n"+
		"\x1b[35m↳\x1b[0m coder \x1b[2mtwo\x1b[0m  \x1b[31m✗ stopped\x1b[0m\x1b[2m  Process "+process+"\x1b[0m\n"+
		"\x1b[35m↳\x1b[0m coder  \x1b[31m✗ message_denied\x1b[0m\n"+
		"\x1b[35m↳\x1b[0m coder \x1b[2ma-very-long-th…\x1b[0m  \x1b[31m✗ driver_failed\x1b[0m\n"+
		"\x1b[35m↳\x1b[0m reviewer \x1b[2mr\x1b[0m  \x1b[32m✓\x1b[0m \x1b[2m1.0s\x1b[0m\x1b[2m  Process "+process+"  change 0123456789ab…  candidate fedcba987654…\x1b[0m\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	if out.Len() != 0 {
		t.Errorf("stdout %q", out)
	}
	for _, c := range []struct {
		event sessionEvent
		want  string
	}{
		{reply("coder", "one", "succeeded", "", 12000, process, change), "↳ coder one  ✓ 12s  Process " + process + "  change " + change},
		{reply("coder", "one", "succeeded", "", 12000, process, "none"), "↳ coder one  ✓ 12s  Process " + process + "  no change"},
		{reply("coder", "one", "succeeded", "", 12000, process, "unavailable"), "↳ coder one  ✓ 12s  Process " + process + "  change not captured"},
		{reply("coder", "", "succeeded", "", 12000), "↳ coder  ✓ 12s"},
		{reply("reviewer", "r", "succeeded", "", 12000, process, change, candidate), "↳ reviewer r  ✓ 12s  Process " + process + "  change " + change + "  candidate " + candidate},
	} {
		if got, ok := readReply(c.event.Text); !ok || got.line() != c.want {
			t.Errorf("plain line %q, want %q", got.line(), c.want)
		}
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
// list bullets kept, and the rest as it came, an escape in reverse-video
// caret notation.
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
		"  * two *stars*, an unpaired ** and \x1b[7m^[\x1b[27m[31m\n" +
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

// A themed answer or command shows as it was written: a tab stays a tab
// and a backslash one backslash. Any other control character, a format
// character, a separator and a byte that is not UTF-8 shows in reverse
// video in caret notation, so the terminal gets none of them as it is.
// Verifies: S1.13.1.
func TestShown(t *testing.T) {
	rev := func(s string) string { return "\x1b[7m" + s + "\x1b[27m" }
	for in, want := range map[string]string{
		"a\tb\\c \\x1b":            "a\tb\\c \\x1b",
		"echo hi\x1b[2K\r$ ls":     "echo hi" + rev("^[") + "[2K" + rev("^M") + "$ ls",
		"bell\x07 del\x7f nul\x00": "bell" + rev("^G") + " del" + rev("^?") + " nul" + rev("^@"),
		"c1 \xc2\x9b2K":            "c1 " + rev("M-^[") + "2K",
		"bad \xff byte":            "bad " + rev("M-^?") + " byte",
		"rtl \xe2\x80\xaeobil":     "rtl " + rev("<U+202E>") + "obil",
		"line\xe2\x80\xa8":         "line" + rev("<U+2028>"),
		"plain ünïcode – 你好 😀":     "plain ünïcode – 你好 😀",
	} {
		if got := shown(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// A line is measured in the columns a terminal gives it: two for a wide
// character or an emoji, none for a combining mark, a tab at its widest,
// and a control character as its notation. A cut keeps within them and
// never parts a character from its combining mark.
// Verifies: S1.13.1.
func TestColumns(t *testing.T) {
	for in, want := range map[string]int{"abc": 3, "你好": 4, "😀!": 3, "e\u0301": 1, "a\tb": 10, "\x1b[2K": 5,
		"\u202e": 8, "한글": 4, "ｆｕｌｌ": 8, "✓ ✗ ● ·": 7} {
		if got := columns(in); got != want {
			t.Errorf("%q: got %d, want %d", in, got, want)
		}
	}
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"你好世界", 8, "你好世界"},
		{"你好世界", 5, "你好…"},
		{"你好世界", 4, "你…"},
		{"cafe\u0301 au lait", 5, "cafe\u0301…"},
		{"ab😀cd", 4, "ab…"},
		{"\x1b[2J", 3, "\x1b[7m^[\x1b[27m…"},
	} {
		if got := fit(tc.in, tc.n); got != tc.want {
			t.Errorf("fit(%q, %d): got %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

// A command with wide characters is cut to the terminal's columns, on the
// status line and on its tool line, so neither wraps and clearing the
// status line erases all of it.
// Verifies: S1.13.1.
func TestThemeWide(t *testing.T) {
	th, _, screen, _ := testTheme()
	th.width = func() int { return 20 }
	th.live = true
	th.begin()
	th.event(sessionEvent{Type: "command", Text: "echo 你好世界你好世界"})
	th.event(sessionEvent{Type: "exit", Text: "exit 0"})
	th.end()
	if got, want := screen.String(), "\r\x1b[2K\x1b[2mthinking · 0s\x1b[0m"+
		"\r\x1b[2K\x1b[2m$ echo 你好世… · 0s\x1b[0m"+
		"\r\x1b[2K\x1b[35m$\x1b[0m \x1b[2mecho 你好世…\x1b[0m  \x1b[32m✓\x1b[0m \x1b[2m0.0s\x1b[0m\n"+
		"\r\x1b[2K\x1b[2mthinking · 0s\x1b[0m\r\x1b[2K"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
}

// A command that starts with blank lines shows its first line that holds
// more than spaces, on the status line and on its tool line alike.
// Verifies: S1.13.1.
func TestThemeCommandNewline(t *testing.T) {
	th, _, screen, _ := testTheme()
	th.live = true
	th.begin()
	th.event(sessionEvent{Type: "command", Text: "\n  \ncd /tmp\r\n\nls\n"})
	th.event(sessionEvent{Type: "exit", Text: "exit 1"})
	th.end()
	if got, want := screen.String(), "\r\x1b[2K\x1b[2mthinking · 0s\x1b[0m"+
		"\r\x1b[2K\x1b[2m$ cd /tmp · 0s\x1b[0m"+
		"\r\x1b[2K\x1b[35m$\x1b[0m \x1b[2mcd /tmp (+1 line)\x1b[0m  \x1b[31m✗ exit 1\x1b[0m\n"+
		"\r\x1b[2K\x1b[2mthinking · 0s\x1b[0m\r\x1b[2K"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
}

// A themed answer reads and copies as it was written: a tab stays a tab,
// a backslash one backslash, and a carriage return at a line's end goes.
// Verifies: S1.13.1.
func TestThemeAnswerText(t *testing.T) {
	th, out, _, _ := testTheme()
	text := "Use C:\\temp\\new\r\n```\r\n\tfmt.Println(\"a\\tb\")\r\n```\r\nok\r"
	th.event(sessionEvent{Type: "delta", Text: text})
	th.event(answered(text))
	if got, want := out.String(), "\x1b[35m●\x1b[0m Use C:\\temp\\new\n"+
		"  \x1b[2m\tfmt.Println(\"a\\tb\")\x1b[0m\n"+
		"  ok\n"; got != want {
		t.Errorf("stdout:\n got %q\nwant %q", got, want)
	}
}

// A stream that ends inside a fenced block, with a result that differs
// from it, prints the result whole from a fresh start: its own fences
// hidden and the rest in its own face, not all dim. A turn's end forgets
// a fence left open, so the next answer starts outside one.
// Verifies: S1.13.1.
func TestThemeOpenFence(t *testing.T) {
	th, out, _, _ := testTheme()
	th.event(sessionEvent{Type: "delta", Text: "```\nhalf"})
	th.event(answered("## Done\n```\nx := 1\n```\nall **set**"))
	th.begin()
	th.event(sessionEvent{Type: "delta", Text: "~~~\nopen"})
	th.end()
	th.begin()
	th.event(sessionEvent{Type: "delta", Text: "plain\n"})
	if got, want := out.String(), "\x1b[35m●\x1b[0m \x1b[2mhalf\x1b[0m\n"+
		"\x1b[35m●\x1b[0m \x1b[1mDone\x1b[0m\n"+
		"  \x1b[2mx := 1\x1b[0m\n"+
		"  all \x1b[1mset\x1b[0m\n"+
		"\x1b[35m●\x1b[0m \x1b[2mopen\x1b[0m\n"+
		"\x1b[35m●\x1b[0m plain\n"; got != want {
		t.Errorf("stdout:\n got %q\nwant %q", got, want)
	}
}

// A permission request Manager cannot prompt for says so on its own line
// in a themed session, written once the status line is cleared, so the
// next redraw cannot erase it.
// Verifies: S1.13.1.
func TestThemePermissionError(t *testing.T) {
	th, _, screen, _ := testTheme()
	th.live = true
	th.begin()
	invoke := func(ctx context.Context, sink eventSink) error {
		started := sessionEvent{Type: "started"}
		started.ProcessID = "P1"
		if err := sink(started); err != nil {
			return err
		}
		// Long enough for the 250 ms check of pending requests to come
		// twice.
		time.Sleep(600 * time.Millisecond)
		return nil
	}
	pending := func() []runtime.Permission {
		return []runtime.Permission{{ID: "ABC", Process: "P1", State: "pending", Actor: "asker", Tool: "manager.read"}}
	}
	write := func(e sessionEvent) error {
		th.event(e)
		return nil
	}
	if err := permissionTurn(t.Context(), project.Project{Name: "one"}, newInput(), true, pending, invoke, write, th); err != nil {
		t.Fatal(err)
	}
	th.end()
	if got, want := screen.String(), "\r\x1b[2K\x1b[2mthinking · 0s\x1b[0m"+
		"\r\x1b[2K"+`invalid permission ID "ABC": find it with manager permissions, then run manager approve or manager deny`+"\n"; got != want {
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

// An old connections file is refused with its code alone, and text for a
// person adds the rewrite and the heading of docs/reference.md that shows it:
// a turn's line, a themed turn, and the line below ps --check's table that names the
// Actors it blocks. Any other refusal stays as it was.
// Verifies: F1.10.
func TestVersionThreeNext(t *testing.T) {
	next := `rewrite the private connections file in the version 3 form (manager connection path shows where it is); docs/reference.md in the Manager repository shows the before and after under "Upgrade to a version 3 connections.yaml"`
	if got := refusal("connection_requires_version_3", nil); got != "connection_requires_version_3: "+next {
		t.Errorf("refusal %q", got)
	}
	if got := refusal("connection_invalid", &driver.Cause{Reason: "format"}); got != "connection_invalid" {
		t.Errorf("other refusal %q", got)
	}
	th, _, err, _ := testTheme()
	th.event(sessionEvent{Type: "result", TaskResponse: runtime.TaskResponse{Status: "refused", Error: "connection_requires_version_3"}})
	if got, want := err.String(), "\x1b[31m✗ connection_requires_version_3\x1b[0m\n"+next+"\n\n"; got != want {
		t.Errorf("stderr:\n got %q\nwant %q", got, want)
	}
	var out bytes.Buffer
	old := runtime.Readiness{State: "blocked", Reason: "connection_requires_version_3"}
	printNext(&out, []actorStatus{
		{Actor: "chat", Readiness: &old},
		{Actor: "review", Readiness: &runtime.Readiness{State: "blocked", Reason: "login_required"}},
		{Actor: "build", Readiness: &old},
		{Actor: "guest"},
	})
	if got, want := out.String(), "  chat, build: "+next+"\n"; got != want {
		t.Errorf("ps:\n got %q\nwant %q", got, want)
	}
}
