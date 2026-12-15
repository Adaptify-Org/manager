package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// The theme's escapes use the terminal's own 16 colours, so a light or a
// dark terminal shows them in its own shades without being asked: bold,
// dim for all that is not the answer, green for ok, red for an error,
// yellow for a warning, and magenta as the one accent, for what the
// person acts on. Each styled part ends with a reset.
const (
	styleReset  = "\x1b[0m"
	styleBold   = "\x1b[1m"
	styleDim    = "\x1b[2m"
	styleOK     = "\x1b[32m"
	styleError  = "\x1b[31m"
	styleWarn   = "\x1b[33m"
	styleAccent = "\x1b[35m"
	// clearLine moves to the start of the line and erases it.
	clearLine = "\r\x1b[2K"
)

// statusEvery is how often the status line is redrawn while a turn works.
// Its clock counts whole seconds, so once a second shows every change.
const statusEvery = time.Second

// commandShown is the least of a command's first line its tool line
// shows: 12 characters are enough to know a command by. A failure too long
// to leave that much room makes the line wrap instead, as no part of the
// failure is cut.
const commandShown = 12

// defaultWidth is the width a terminal that reports none is taken to have:
// the 80 columns terminals have opened with since the VT100.
const defaultWidth = 80

// themed reports whether text mode draws its theme: only when standard
// output and standard error are both terminals, NO_COLOR is unset or
// empty, TERM is not dumb, and neither --json nor --plain was given.
// Everywhere else the output stays plain, byte for byte, as scripts and
// tests read it.
// Satisfies: S1.13.1.
func themed(o options, terminal func(fd int) bool, getenv func(string) string) bool {
	return !o.json && !o.plain && terminal(1) && terminal(2) && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"
}

// isTerminal reports whether the descriptor is a terminal: only a
// terminal has a window size.
func isTerminal(fd int) bool {
	_, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	return err == nil
}

// terminalWidth is standard error's width in columns, read at each use so
// that a resized window is followed.
func terminalWidth() int {
	if w, err := unix.IoctlGetWinsize(2, unix.TIOCGWINSZ); err == nil && w.Col > 0 {
		return int(w.Col)
	}
	return defaultWidth
}

// theme draws a text session on a terminal: the answer after an accent
// bullet in the default face, with the Markdown models write rendered a
// line at a time, each tool call as one dim line with its outcome, a
// notice amber, a dim footer of what the turn cost, and one status line, redrawn in place
// while the turn works and cleared before anything else is printed. Text
// from a model or a run goes through visible first, so the theme's own
// escapes are the only ones on screen. A nil theme draws nothing.
// Satisfies: S1.13.1.
type theme struct {
	mu       sync.Mutex
	out, err io.Writer
	width    func() int
	now      func() time.Time
	// live draws the status line, every tick while a turn works; a test
	// of the other lines leaves it off, and one of the status line sets no
	// tick.
	live bool
	tick time.Duration
	// shown says a status line is on screen, and drawn what it says; held
	// says a prompt owns the screen, and working that a turn runs.
	shown, held, working bool
	drawn                string
	since                time.Time
	stop                 chan struct{}
	// command is the running shell command, which ends with its exit.
	command   string
	commandAt time.Time
	// recorded says each shell call of the run shows as its command, so
	// the shell's tool name is left out.
	recorded bool
	// partial is the answer's line still coming. answering says the
	// answer's item has begun, so its next line is indented. fence is the
	// marker of the fenced block the answer is in.
	partial   string
	answering bool
	fence     string
	preview   strings.Builder
	footer    string
}

func newTheme(out, err io.Writer) *theme {
	return &theme{out: out, err: err, width: terminalWidth, now: time.Now, live: true, tick: statusEvery}
}

// begin starts a turn: the status line says the model is thinking until
// something happens, and is redrawn every statusEvery.
func (t *theme) begin() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.working, t.since = true, t.now()
	t.command, t.recorded, t.partial, t.answering, t.fence, t.footer = "", false, "", false, "", ""
	t.preview.Reset()
	t.draw()
	if !t.live || t.tick <= 0 {
		return
	}
	stop := make(chan struct{})
	t.stop = stop
	go func() {
		tick := time.NewTicker(t.tick)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				t.mu.Lock()
				t.draw()
				t.mu.Unlock()
			}
		}
	}()
}

// end ends the turn's status line. A turn that ended with no result,
// as Ctrl-C ends one, still shows the answer's last line and its running
// command, as stopped.
func (t *theme) end() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flush()
	if t.command != "" {
		t.finish("")
	}
	t.clear()
	t.working = false
	if t.stop != nil {
		close(t.stop)
		t.stop = nil
	}
}

// hold clears the status line for a prompt or a message that owns the
// screen until release.
func (t *theme) hold() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clear()
	t.held = true
}

func (t *theme) release() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held = false
	t.draw()
}

// draw puts the status line on screen: the running command's first line
// and how long it has run, or what the model is doing and for how long.
// It stays within the width, so that clearing it erases all of it.
func (t *theme) draw() {
	if !t.live || !t.working || t.held {
		return
	}
	text := "thinking · " + clock(t.now().Sub(t.since))
	if t.command != "" {
		first, _, _ := strings.Cut(strings.TrimLeft(t.command, "\n"), "\n")
		text = "$ " + visible(first) + " · " + clock(t.now().Sub(t.commandAt))
	} else if t.partial != "" {
		text = "writing · " + clock(t.now().Sub(t.since))
	}
	text = cut(text, t.width()-1)
	if t.shown && text == t.drawn {
		return
	}
	fmt.Fprint(t.err, clearLine+styleDim+text+styleReset)
	t.shown, t.drawn = true, text
}

func (t *theme) clear() {
	if t.shown {
		fmt.Fprint(t.err, clearLine)
		t.shown = false
	}
}

// event draws one event of a turn.
func (t *theme) event(e sessionEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch e.Type {
	case "session", "closed":
		t.clear()
		fmt.Fprintln(t.out, e.SessionID)
	case "record":
		t.recorded = true
	case "tool":
		if t.recorded && e.Tool == "manager.shell" {
			break
		}
		t.flush()
		t.toolLine(styleAccent + "•" + styleReset + " " + styleDim + cut(visible(e.Tool), t.width()-2) + styleReset)
	case "command":
		t.flush()
		if t.command != "" {
			// The record shows each command's end before the next one
			// starts; a command shown without one keeps its line.
			t.finish("unknown")
		}
		t.command, t.commandAt = e.Text, t.now()
	case "exit":
		t.flush()
		t.finish(e.Text)
	case "notice":
		// A warning: the conversation was lost or ended, and the next
		// turn starts a new one.
		t.flush()
		t.toolLine(t.warn(visible(e.Text)))
	case "delta":
		t.preview.WriteString(e.Text)
		t.partial += e.Text
		for {
			line, rest, ok := strings.Cut(t.partial, "\n")
			if !ok {
				break
			}
			t.answerLine(line)
			t.partial = rest
		}
	case "meter":
		if t.footer == "" {
			t.footer = e.Text
		}
	case "footer":
		t.footer = e.Text
	case "result":
		t.result(e)
	}
	t.draw()
}

// toolLine prints a finished tool call's line. The answer's next line
// starts a new item.
func (t *theme) toolLine(line string) {
	t.clear()
	fmt.Fprintln(t.err, line)
	t.answering = false
}

// finish prints the running command's one line: the accent $, its first
// line cut to the width and how many more lines it had, dim, then a green
// check with the time it took, or a red cross with exit N, stopped or the
// failure. An exit with no command shown before it prints as it came.
func (t *theme) finish(status string) {
	if t.command == "" {
		t.toolLine(styleDim + visible(status) + styleReset)
		return
	}
	first, rest, more := strings.Cut(strings.TrimRight(t.command, "\n"), "\n")
	extra := ""
	if n := strings.Count(rest, "\n") + 1; more && n == 1 {
		extra = " (+1 line)"
	} else if more {
		extra = fmt.Sprintf(" (+%d lines)", n)
	}
	outcome, plain := "", ""
	switch failure, failed := strings.CutPrefix(status, "failed: "); {
	case status == "unknown":
	case status == "exit 0":
		took := took(t.now().Sub(t.commandAt))
		outcome, plain = styleOK+"✓"+styleReset+" "+styleDim+took+styleReset, "✓ "+took
	case status == "exit stopped" || status == "":
		outcome, plain = styleError+"✗ stopped"+styleReset, "✗ stopped"
	case failed:
		outcome, plain = styleError+"✗ "+visible(failure)+styleReset, "✗ "+visible(failure)
	default:
		outcome, plain = styleError+"✗ "+visible(status)+styleReset, "✗ "+visible(status)
	}
	if outcome != "" {
		outcome, plain = "  "+outcome, "  "+plain
	}
	room := max(t.width()-utf8.RuneCountInString("$ "+extra+plain), commandShown)
	t.toolLine(styleAccent + "$" + styleReset + " " + styleDim + cut(visible(first), room) + extra + styleReset + outcome)
	t.command = ""
}

// flush prints the answer's line still coming as a line of its own,
// before a line that came after it, so nothing shows out of order.
func (t *theme) flush() {
	if t.partial != "" {
		t.answerLine(t.partial)
		t.partial = ""
	}
}

// answerLine prints one line of the answer, rendered: the first after an
// accent bullet, the rest indented under it.
func (t *theme) answerLine(raw string) {
	line, show := t.markdown(visible(raw))
	if !show {
		return
	}
	t.clear()
	switch {
	case line == "":
		fmt.Fprintln(t.out)
	case t.answering:
		fmt.Fprintln(t.out, "  "+line)
	default:
		fmt.Fprintln(t.out, styleAccent+"●"+styleReset+" "+line)
		t.answering = true
	}
}

// markdown renders one complete line of the Markdown models write: a
// heading in bold, **bold** in bold, `code` and fenced blocks dim, with
// the fences themselves not shown. List bullets and all it does not
// recognise stay as they came.
func (t *theme) markdown(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if t.fence != "" {
		if strings.HasPrefix(trimmed, t.fence) {
			t.fence = ""
			return "", false
		}
		return styleDim + line + styleReset, true
	}
	for _, fence := range []string{"```", "~~~"} {
		if strings.HasPrefix(trimmed, fence) {
			t.fence = fence
			return "", false
		}
	}
	if level := len(line) - len(strings.TrimLeft(line, "#")); level >= 1 && level <= 6 && strings.HasPrefix(line[level:], " ") {
		return styleBold + inline(strings.TrimLeft(line[level:], " "), styleBold) + styleReset, true
	}
	return inline(line, ""), true
}

// inline renders the spans of one line: **bold** in bold and `code` dim.
// A marker without its pair stays as it came. base is the face the line
// returns to after a span.
func inline(s, base string) string {
	var b strings.Builder
	for len(s) > 0 {
		if s[0] == '`' {
			if end := strings.IndexByte(s[1:], '`'); end > 0 {
				b.WriteString(styleDim + s[1:1+end] + styleReset + base)
				s = s[end+2:]
				continue
			}
		} else if strings.HasPrefix(s, "**") {
			if end := strings.Index(s[2:], "**"); end > 0 {
				b.WriteString(styleBold + inline(s[2:2+end], styleBold) + styleReset + base)
				s = s[end+4:]
				continue
			}
		}
		b.WriteByte(s[0])
		s = s[1:]
	}
	return b.String()
}

// result ends the turn: what is left of the answer, a command still
// running as stopped, a refusal's first line red with what to do in the
// default face, the dim footer and a blank line before the next turn.
func (t *theme) result(e sessionEvent) {
	t.flush()
	if t.command != "" {
		t.finish("")
	}
	t.clear()
	t.working = false
	var answer string
	if e.Error != "" {
		head, next := refusalParts(e.Error, e.Cause)
		fmt.Fprintln(t.err, styleError+"✗ "+visible(head)+styleReset)
		if next != "" {
			fmt.Fprintln(t.err, visible(next))
		}
	} else if json.Unmarshal(e.Result, &answer) != nil {
		t.answering = false
		t.answerText(string(e.Result))
	} else if answer != t.preview.String() {
		t.answering = false
		t.answerText(answer)
	}
	if t.footer != "" {
		fmt.Fprintln(t.err, styleDim+visible(t.footer)+styleReset)
	}
	fmt.Fprintln(t.err)
	t.preview.Reset()
	t.footer, t.fence = "", ""
}

// answerText prints a whole answer a line at a time.
func (t *theme) answerText(text string) {
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		t.answerLine(line)
	}
}

// prompt is what the person types after: an accent mark.
func (t *theme) prompt() string {
	return styleAccent + "›" + styleReset + " "
}

// heading shows a permission prompt's first line, its heading, amber: it
// warns that the model asks for more than it has.
func (t *theme) heading(prompt string) string {
	head, rest, _ := strings.Cut(strings.TrimPrefix(prompt, "\n"), "\n")
	return "\n" + styleWarn + head + styleReset + "\n" + rest
}

// warn shows a line amber.
func (t *theme) warn(line string) string {
	return styleWarn + line + styleReset
}

// cut shortens s to n characters, the last of them an ellipsis.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	if n < 1 {
		return ""
	}
	runes := []rune(s)
	return string(runes[:n-1]) + "…"
}

// clock writes whole seconds as 45s or 2m05s.
func clock(d time.Duration) string {
	s := int64(max(d, 0) / time.Second)
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

// took writes how long a command ran: tenths of a second below ten
// seconds, where they tell a quick command from a slow one, and whole
// seconds above.
func took(d time.Duration) string {
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", max(d, 0).Seconds())
	}
	return clock(d)
}
