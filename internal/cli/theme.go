package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// The theme's escapes use the terminal's own 16 colours, so a light or a
// dark terminal shows them in its own shades without being asked: bold,
// dim for all that is not the answer, green for ok, red for an error,
// yellow for a warning, and magenta as the one accent, for what the
// person acts on. Each styled part ends with a reset. Reverse video marks
// a character the terminal must not get as it is, and ends with its own
// reset so the face around it goes on.
const (
	styleReset     = "\x1b[0m"
	styleBold      = "\x1b[1m"
	styleDim       = "\x1b[2m"
	styleOK        = "\x1b[32m"
	styleError     = "\x1b[31m"
	styleWarn      = "\x1b[33m"
	styleAccent    = "\x1b[35m"
	styleReverse   = "\x1b[7m"
	styleNoReverse = "\x1b[27m"
	// clearLine moves to the start of the line and erases it.
	clearLine = "\r\x1b[2K"
)

// statusEvery is how often the status line is redrawn while a turn works.
// Its clock counts whole seconds, so once a second shows every change.
const statusEvery = time.Second

// commandShown is the least of a command's first line its tool line
// shows: 12 columns are enough to know a command by. A failure too long
// to leave that much room makes the line wrap instead, as no part of the
// failure is cut.
const commandShown = 12

// defaultWidth is the width a terminal that reports none is taken to have:
// the 80 columns terminals have opened with since the VT100.
const defaultWidth = 80

// tabColumns is the most columns a tab can take: a terminal's tab stops
// are 8 columns apart unless it is told otherwise. A line is measured
// with its tabs at their widest, so it never wraps.
const tabColumns = 8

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
// notice amber, a dim footer of what the turn cost, and one status line,
// redrawn in place while the turn works. Every write to the terminal goes
// through put, which clears the status line first. The answer and each
// command show as they were written, through shown, so the theme's own
// escapes are the only ones the terminal gets; other text from a model or
// a run goes through visible. A nil theme draws nothing.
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
	t.command, t.recorded, t.footer = "", false, ""
	t.restart()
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
// command, as stopped. The renderer forgets the turn's answer.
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
	t.restart()
	t.working = false
	if t.stop != nil {
		close(t.stop)
		t.stop = nil
	}
}

// restart forgets what the renderer knew of an answer: the line still
// coming, the item it is in and the fenced block it is in.
func (t *theme) restart() {
	t.partial, t.answering, t.fence = "", false, ""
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

// say writes text to standard error. On a themed terminal it clears the
// status line first, which the next tick draws again below it; without
// the theme it writes the text as it is.
func (t *theme) say(text string) {
	if t == nil {
		fmt.Fprint(os.Stderr, text)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.put(t.err, text)
}

// put is the one place the theme writes to the terminal: it clears the
// status line, if one is on screen, and writes text.
func (t *theme) put(w io.Writer, text string) {
	t.clear()
	fmt.Fprint(w, text)
}

// draw puts the status line on screen: the running command's first line
// and how long it has run, or what the model is doing and for how long.
// It stays within the width, so that clearing it erases all of it.
func (t *theme) draw() {
	if !t.live || !t.working || t.held {
		return
	}
	room := t.width() - 1
	text := fit("thinking · "+clock(t.now().Sub(t.since)), room)
	if t.command != "" {
		first, _ := commandLines(t.command)
		tail := " · " + clock(t.now().Sub(t.commandAt))
		if left := room - columns("$ "+tail); left >= 1 {
			text = "$ " + fit(first, left) + tail
		} else {
			text = fit("$ "+first, room)
		}
	} else if t.partial != "" {
		text = fit("writing · "+clock(t.now().Sub(t.since)), room)
	}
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
		t.put(t.out, e.SessionID+"\n")
	case "record":
		t.recorded = true
	case "tool":
		// A recorded run shows each shell call as its command and each
		// send call as the teammate's line, so not as a tool name.
		if t.recorded && (e.Tool == "manager.shell" || e.Tool == "manager.send") {
			break
		}
		t.flush()
		t.toolLine(styleAccent + "•" + styleReset + " " + styleDim + fit(visible(e.Tool), t.width()-2) + styleReset)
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
	case "reply":
		if c, ok := readReply(e.Text); ok {
			t.flush()
			t.replyLine(c)
		}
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
	t.put(t.err, line+"\n")
	t.answering = false
}

// commandLines is a command's first line that holds more than spaces,
// without a carriage return at its end, and how many such lines follow
// it.
func commandLines(command string) (first string, more int) {
	for _, line := range strings.Split(command, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.TrimSpace(line) == "":
		case first == "":
			first = line
		default:
			more++
		}
	}
	return first, more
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
	first, more := commandLines(t.command)
	extra := ""
	if more == 1 {
		extra = " (+1 line)"
	} else if more > 1 {
		extra = fmt.Sprintf(" (+%d lines)", more)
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
	room := max(t.width()-columns("$ "+extra+plain), commandShown)
	t.toolLine(styleAccent + "$" + styleReset + " " + styleDim + fit(first, room) + extra + styleReset + outcome)
	t.command = ""
}

// sentReply is one manager.send call as the run's record keeps it when
// the call ends: the teammate, the thread, the status and code its reply
// ended with, the milliseconds it took, and the Process that answered and
// the change in its copy, or the change it read and the candidate Manager
// recorded of it. Manager wrote each, never the teammate.
type sentReply struct {
	Actor     string `json:"actor"`
	Thread    string `json:"thread"`
	Status    string `json:"status"`
	Error     string `json:"error"`
	MS        int64  `json:"ms"`
	Process   string `json:"process"`
	Change    string `json:"change"`
	Candidate string `json:"candidate"`
}

func readReply(body string) (sentReply, bool) {
	var c sentReply
	return c, json.Unmarshal([]byte(body), &c) == nil && c.Actor != ""
}

// outcome is how the call ended: true and the time it took, or false and
// stopped or the code it ended with.
func (c sentReply) outcome() (bool, string) {
	switch {
	case c.Status == "succeeded":
		return true, took(time.Duration(c.MS) * time.Millisecond)
	case c.Status == "stopped":
		return false, "stopped"
	case c.Error != "":
		return false, c.Error
	}
	return false, c.Status
}

// line is the call's line without the theme: the teammate, the thread,
// a check with the time or a cross with the code, and the Process and its
// change.
func (c sentReply) line() string {
	ok, text := c.outcome()
	mark := "✗ "
	if ok {
		mark = "✓ "
	}
	return "↳ " + visible(c.Actor) + c.thread(visible(c.Thread)) + "  " + mark + visible(text) + c.ids(false)
}

// ids is the Process that answered, what changed in its copy and the
// candidate recorded of a change it read, each after two spaces, or
// nothing for a send no task answered. short gives a change and a
// candidate by their first 12 digits, as the theme shows them.
// Satisfies: S1.13.1.
func (c sentReply) ids(short bool) string {
	if c.Process == "" {
		return ""
	}
	text := "  Process " + visible(c.Process)
	switch change := visible(c.Change); {
	case change == "":
	case change == "none":
		text += "  no change"
	case change == "unavailable":
		text += "  change not captured"
	case short && len(change) > 12:
		text += "  change " + change[:12] + "…"
	default:
		text += "  change " + change
	}
	switch candidate := visible(c.Candidate); {
	case candidate == "":
	case short && len(candidate) > 12:
		text += "  candidate " + candidate[:12] + "…"
	default:
		text += "  candidate " + candidate
	}
	return text
}

// thread is the space and thread after the teammate, or nothing for a
// send that named no thread.
func (c sentReply) thread(shown string) string {
	if c.Thread == "" {
		return ""
	}
	return " " + shown
}

// replyLine prints a manager.send call's one line: the accent arrow, the
// teammate, its thread dim, then a green check with the time it took, or
// a red cross with stopped or the code, and dim the Process and its
// change.
// Satisfies: S1.13.1.
func (t *theme) replyLine(c sentReply) {
	ok, text := c.outcome()
	outcome, plain := styleError+"✗ "+visible(text)+styleReset, "✗ "+visible(text)
	if ok {
		outcome, plain = styleOK+"✓"+styleReset+" "+styleDim+text+styleReset, "✓ "+text
	}
	ids := c.ids(true)
	if ids != "" {
		outcome += styleDim + ids + styleReset
	}
	room := max(t.width()-columns("↳ "+visible(c.Actor)+"   "+plain+ids), commandShown)
	t.toolLine(styleAccent + "↳" + styleReset + " " + visible(c.Actor) + c.thread(styleDim+fit(visible(c.Thread), room)+styleReset) + "  " + outcome)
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
// accent bullet, the rest indented under it. A carriage return at the
// line's end is dropped.
func (t *theme) answerLine(raw string) {
	line, show := t.markdown(shown(strings.TrimSuffix(raw, "\r")))
	switch {
	case !show:
	case line == "":
		t.put(t.out, "\n")
	case t.answering:
		t.put(t.out, "  "+line+"\n")
	default:
		t.put(t.out, styleAccent+"●"+styleReset+" "+line+"\n")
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
// default face, the dim footer and a blank line before the next turn. An
// answer that differs from what streamed prints whole, rendered from a
// fresh start, as no fence the stream left open holds it.
func (t *theme) result(e sessionEvent) {
	t.flush()
	if t.command != "" {
		t.finish("")
	}
	var answer string
	if e.Error != "" {
		head, next := refusalParts(e.Error, e.Cause)
		t.put(t.err, styleError+"✗ "+visible(head)+styleReset+"\n")
		if next != "" {
			t.put(t.err, visible(next)+"\n")
		}
	} else if json.Unmarshal(e.Result, &answer) != nil {
		t.restart()
		t.answerText(string(e.Result))
	} else if answer != t.preview.String() {
		t.restart()
		t.answerText(answer)
	}
	t.working = false
	// Manager writes the footer: the lead's line, then the teammates' one
	// when the turn has replies.
	for line := range strings.SplitSeq(t.footer, "\n") {
		if line != "" {
			t.put(t.err, styleDim+visible(line)+styleReset+"\n")
		}
	}
	t.put(t.err, "\n")
	t.restart()
	t.preview.Reset()
	t.footer = ""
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
// warns that the model asks for more than it has. Without the theme the
// prompt stays as it is.
func (t *theme) heading(prompt string) string {
	if t == nil {
		return prompt
	}
	head, rest, _ := strings.Cut(strings.TrimPrefix(prompt, "\n"), "\n")
	return "\n" + styleWarn + head + styleReset + "\n" + rest
}

// warn shows a line amber.
func (t *theme) warn(line string) string {
	return styleWarn + line + styleReset
}

// shown is text from a model or a run as a themed terminal shows it: as
// it was written, a tab as a tab and a backslash as one backslash, so a
// command or a code block reads and copies as it was. Any other control
// character, a format or direction character, a line or paragraph
// separator and a byte that is not UTF-8 shows in reverse video, in caret
// notation: ^[ for the escape character, M-^[ for its C1 form and for a
// stray byte, and <U+202E> for a format character. Its face tells it from
// the model's own text, and the terminal never gets it as it is.
func shown(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if mark := notation(r, s[0], size); mark != "" {
			b.WriteString(styleReverse + mark + styleNoReverse)
		} else {
			b.WriteString(s[:size])
		}
		s = s[size:]
	}
	return b.String()
}

// notation is how shown writes one character the terminal must not get
// as it is, and empty for one it may. first is the character's first
// byte, and size its length, 1 for a byte that is not UTF-8.
func notation(r rune, first byte, size int) string {
	switch {
	case r == '\t':
		return ""
	case r == utf8.RuneError && size == 1:
		return "M-" + caret(rune(first&0x7f))
	case r < 0x20 || r == 0x7f:
		return caret(r)
	case r >= 0x80 && r < 0xa0:
		return "M-" + caret(r-0x80)
	case unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
		return fmt.Sprintf("<U+%04X>", r)
	}
	return ""
}

// caret writes a character below 0x80 as cat -v does: ^@ to ^_ for a
// control character, ^? for DEL, and any other as itself.
func caret(r rune) string {
	switch {
	case r < 0x20:
		return "^" + string(r+'@')
	case r == 0x7f:
		return "^?"
	}
	return string(r)
}

// columns is how many terminal columns text takes once shown: two for an
// East Asian wide or full-width character or an emoji, none for a
// combining mark, tabColumns for a tab, the length of its notation for a
// character shown in caret notation, and one for any other.
func columns(s string) int {
	n := 0
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		n += runeColumns(r, s[0], size)
		s = s[size:]
	}
	return n
}

func runeColumns(r rune, first byte, size int) int {
	if r == '\t' {
		return tabColumns
	}
	if mark := notation(r, first, size); mark != "" {
		return len(mark)
	}
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	case unicode.Is(wideRunes, r):
		return 2
	}
	return 1
}

// fit shows text in at most n columns, cut with an ellipsis when it is
// wider. A cut never splits a character from its combining marks.
func fit(s string, n int) string {
	if columns(s) <= n {
		return shown(s)
	}
	if n < 1 {
		return ""
	}
	used, end := 0, 0
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		w := runeColumns(r, s[end], size)
		if used+w > n-1 {
			break
		}
		used += w
		end += size
	}
	return shown(s[:end]) + "…"
}

// wideRunes are the characters a terminal shows two columns wide: those
// Unicode 15.1's EastAsianWidth.txt marks W or F, the emoji among them,
// with a few neighbouring blocks taken whole. Taking a narrow symbol
// there as wide only cuts its line a column early.
var wideRunes = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x1100, Hi: 0x115f, Stride: 1}, // Hangul Jamo initial consonants
		{Lo: 0x231a, Hi: 0x231b, Stride: 1}, // watch, hourglass
		{Lo: 0x2329, Hi: 0x232a, Stride: 1}, // angle brackets
		{Lo: 0x23e9, Hi: 0x23ec, Stride: 1}, // emoji arrows
		{Lo: 0x23f0, Hi: 0x23f0, Stride: 1},
		{Lo: 0x23f3, Hi: 0x23f3, Stride: 1},
		{Lo: 0x25fd, Hi: 0x25fe, Stride: 1},
		{Lo: 0x2614, Hi: 0x2615, Stride: 1},
		{Lo: 0x2648, Hi: 0x2653, Stride: 1}, // zodiac
		{Lo: 0x267f, Hi: 0x267f, Stride: 1},
		{Lo: 0x2693, Hi: 0x2693, Stride: 1},
		{Lo: 0x26a1, Hi: 0x26a1, Stride: 1},
		{Lo: 0x26aa, Hi: 0x26ab, Stride: 1},
		{Lo: 0x26bd, Hi: 0x26be, Stride: 1},
		{Lo: 0x26c4, Hi: 0x26c5, Stride: 1},
		{Lo: 0x26ce, Hi: 0x26ce, Stride: 1},
		{Lo: 0x26d4, Hi: 0x26d4, Stride: 1},
		{Lo: 0x26ea, Hi: 0x26ea, Stride: 1},
		{Lo: 0x26f2, Hi: 0x26f3, Stride: 1},
		{Lo: 0x26f5, Hi: 0x26f5, Stride: 1},
		{Lo: 0x26fa, Hi: 0x26fa, Stride: 1},
		{Lo: 0x26fd, Hi: 0x26fd, Stride: 1},
		{Lo: 0x2705, Hi: 0x2705, Stride: 1}, // the emoji check mark, not ✓
		{Lo: 0x270a, Hi: 0x270b, Stride: 1},
		{Lo: 0x2728, Hi: 0x2728, Stride: 1},
		{Lo: 0x274c, Hi: 0x274c, Stride: 1}, // the emoji cross mark, not ✗
		{Lo: 0x274e, Hi: 0x274e, Stride: 1},
		{Lo: 0x2753, Hi: 0x2755, Stride: 1},
		{Lo: 0x2757, Hi: 0x2757, Stride: 1},
		{Lo: 0x2795, Hi: 0x2797, Stride: 1},
		{Lo: 0x27b0, Hi: 0x27b0, Stride: 1},
		{Lo: 0x27bf, Hi: 0x27bf, Stride: 1},
		{Lo: 0x2b1b, Hi: 0x2b1c, Stride: 1},
		{Lo: 0x2b50, Hi: 0x2b50, Stride: 1},
		{Lo: 0x2b55, Hi: 0x2b55, Stride: 1},
		{Lo: 0x2e80, Hi: 0x303e, Stride: 1}, // CJK radicals, symbols and punctuation
		{Lo: 0x3041, Hi: 0x4dbf, Stride: 1}, // kana, Bopomofo, Hangul compatibility, CJK extension A
		{Lo: 0x4e00, Hi: 0xa4cf, Stride: 1}, // CJK unified ideographs, Yi
		{Lo: 0xa960, Hi: 0xa97f, Stride: 1}, // Hangul Jamo extended A
		{Lo: 0xac00, Hi: 0xd7a3, Stride: 1}, // Hangul syllables
		{Lo: 0xf900, Hi: 0xfaff, Stride: 1}, // CJK compatibility ideographs
		{Lo: 0xfe10, Hi: 0xfe19, Stride: 1}, // vertical forms
		{Lo: 0xfe30, Hi: 0xfe6f, Stride: 1}, // CJK compatibility and small forms
		{Lo: 0xff00, Hi: 0xff60, Stride: 1}, // full-width forms
		{Lo: 0xffe0, Hi: 0xffe6, Stride: 1}, // full-width signs
	},
	R32: []unicode.Range32{
		{Lo: 0x16fe0, Hi: 0x16fe4, Stride: 1},
		{Lo: 0x16ff0, Hi: 0x16ff1, Stride: 1},
		{Lo: 0x17000, Hi: 0x18cd5, Stride: 1}, // Tangut, Khitan
		{Lo: 0x18d00, Hi: 0x18d08, Stride: 1},
		{Lo: 0x1aff0, Hi: 0x1b2fb, Stride: 1}, // kana supplements, Nushu
		{Lo: 0x1f004, Hi: 0x1f004, Stride: 1},
		{Lo: 0x1f0cf, Hi: 0x1f0cf, Stride: 1},
		{Lo: 0x1f18e, Hi: 0x1f18e, Stride: 1},
		{Lo: 0x1f191, Hi: 0x1f19a, Stride: 1},
		{Lo: 0x1f200, Hi: 0x1f202, Stride: 1},
		{Lo: 0x1f210, Hi: 0x1f23b, Stride: 1},
		{Lo: 0x1f240, Hi: 0x1f248, Stride: 1},
		{Lo: 0x1f250, Hi: 0x1f251, Stride: 1},
		{Lo: 0x1f260, Hi: 0x1f265, Stride: 1},
		{Lo: 0x1f300, Hi: 0x1f64f, Stride: 1}, // pictographs, emoticons
		{Lo: 0x1f680, Hi: 0x1f6ff, Stride: 1}, // transport and map symbols
		{Lo: 0x1f7e0, Hi: 0x1f7eb, Stride: 1},
		{Lo: 0x1f7f0, Hi: 0x1f7f0, Stride: 1},
		{Lo: 0x1f90c, Hi: 0x1f9ff, Stride: 1}, // supplemental pictographs
		{Lo: 0x1fa70, Hi: 0x1faff, Stride: 1}, // pictographs extended A
		{Lo: 0x20000, Hi: 0x2fffd, Stride: 1}, // CJK extensions B to F
		{Lo: 0x30000, Hi: 0x3fffd, Stride: 1}, // CJK extensions G and H
	},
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
