package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"

	"manager/internal/driver"
	"manager/internal/shell"
	"manager/runtime"
)

// A JSON client submits one ordinary Manager request per line. Only a
// result concludes a turn. In text mode Manager generates the request ID
// and shows commands, exits and a meter line, which JSON leaves out.
// Satisfies: F1.13, S1.13.1.
type sessionEvent struct {
	Permission *runtime.Permission `json:"permission,omitempty"`

	Type      string `json:"type"`
	SessionID string `json:"session_id,omitempty"`
	Text      string `json:"text,omitempty"`
	Tool      string `json:"tool,omitempty"`
	runtime.TaskResponse
}

type eventSink func(sessionEvent) error

func turn(ctx context.Context, s *runtime.Session, data []byte, write eventSink) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var failure error
	result := s.Turn(ctx, bytes.NewReader(data), func(kind, value string) {
		event := sessionEvent{Type: kind}
		switch kind {
		case "started":
			event.ProcessID = value
		case "tool":
			event.Tool = value
		case "delta", "message", "command", "exit", "meter", "footer", "notice", "reply":
			event.Text = value
		case "record":
		default:
			return
		}
		if failure == nil {
			failure = write(event)
			if failure != nil {
				cancel()
			}
		}
	})
	if failure != nil {
		return failure
	}
	return write(sessionEvent{Type: "result", TaskResponse: result})
}

// hostShellNext says what the operator can do instead of each refusal of
// an Actor with a host shell, by its reason.
var hostShellNext = map[string]string{
	"foreground": "talk to it in manager session ACTOR on your own terminal, without --json, --detach or --resume",
	"message":    "it takes no messages from other Actors; ask it yourself in manager session ACTOR",
	"instances":  "let the Actor run one task at a time: no instances setting and a concurrency of 1",
	"handoff":    "it hands over nothing; look at its changes yourself, with git in your folder",
	"board":      "it takes no board work; give it the work yourself in manager session ACTOR",
}

// versionThreeNext says what to do with a connections file in an old form,
// which Manager refuses and never converts.
const versionThreeNext = `rewrite the private connections file in the version 3 form (manager connection path shows where it is); docs/reference.md in the Manager repository shows the before and after under "Upgrade to a version 3 connections.yaml"`

// refusal is the line text mode shows for a refused or failed turn: the
// code, for an Actor with a host shell its reason, and what to do instead
// when Manager knows it.
// Satisfies: S1.21.5, F1.10.
func refusal(code string, cause *driver.Cause) string {
	head, next := refusalParts(code, cause)
	if next == "" {
		return head
	}
	return head + ": " + next
}

// refusalParts is a refusal as what went wrong and, when known, what to
// do instead, which a themed session shows on lines of their own.
func refusalParts(code string, cause *driver.Cause) (head, next string) {
	if code == "connection_requires_version_3" {
		return code, versionThreeNext
	}
	if code != "host_shell_refused" || cause == nil {
		return code, ""
	}
	return code + cause.Text(), hostShellNext[cause.Reason]
}

// commandLine shows a shell command on one line: its first line, in
// visible form, and how many more it has. The run's record holds it whole.
// Satisfies: S1.13.1.
func commandLine(command string) string {
	first, rest, more := strings.Cut(strings.TrimRight(command, "\n"), "\n")
	first = visible(first)
	if !more {
		return "$ " + first
	}
	if n := strings.Count(rest, "\n") + 1; n > 1 {
		return fmt.Sprintf("$ %s (+%d more lines)", first, n)
	}
	return "$ " + first + " (+1 more line)"
}

// visible shows text from a run or a model without letting the terminal
// act on it: every control character, a byte that is not UTF-8, a format
// character such as a direction override and a line or paragraph
// separator appear as escapes like \x1b, and a backslash appears doubled,
// so text that spells out an escape cannot pass for one. A command could
// otherwise erase, hide or reorder its own line, and that line is how the
// operator follows an Actor that runs without a sandbox.
// Satisfies: S1.13.1.
func visible(text string) string {
	var b strings.Builder
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, text[0])
		case r < utf8.RuneSelf && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(text[:size])
		}
		text = text[size:]
	}
	return b.String()
}

// visibleLines is visible for text of several lines: each line on its own,
// so that the line breaks stay.
func visibleLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = visible(line)
	}
	return strings.Join(lines, "\n")
}

// input hands each line of standard input to its owner: the permission
// prompt on screen when the line arrives, or else the conversation. The
// arrival decides, under one lock, so a line typed ahead stays the
// conversation's, and a line that arrives while a prompt is on screen
// answers that prompt, or goes with the prompt if it is withdrawn first:
// it never reaches the model.
// Satisfies: S1.13.1.
type input struct {
	mu sync.Mutex
	// changed is closed and replaced at each change, which wakes a wait.
	changed chan struct{}
	// lines are the conversation's lines and answers the prompt's, oldest
	// first.
	lines, answers [][]byte
	asking, ended  bool
	err            error
}

func newInput() *input {
	return &input{changed: make(chan struct{})}
}

// change makes a change under the lock and wakes every wait.
func (in *input) change(f func()) {
	in.mu.Lock()
	defer in.mu.Unlock()
	f()
	close(in.changed)
	in.changed = make(chan struct{})
}

// read reads r a line at a time until it ends. ahead reads each line as
// soon as it is typed, so its arrival decides its owner; it is for a
// person at a terminal, who types few lines. Otherwise, as for piped
// input, the next line is read once the conversation has taken the last.
func (in *input) read(r io.Reader, ahead bool) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), (1<<20)+1)
	for scanner.Scan() {
		line := bytes.Clone(scanner.Bytes())
		in.change(func() {
			if in.asking {
				in.answers = append(in.answers, line)
			} else {
				in.lines = append(in.lines, line)
			}
		})
		in.mu.Lock()
		for !ahead && len(in.lines) > 0 {
			wake := in.changed
			in.mu.Unlock()
			<-wake
			in.mu.Lock()
		}
		in.mu.Unlock()
	}
	in.change(func() { in.ended, in.err = true, scanner.Err() })
}

// take waits for the first line of list, the conversation's lines or the
// prompt's answers, until the input ends or ctx does. Once ctx has ended
// it takes no line.
func (in *input) take(ctx context.Context, list *[][]byte) ([]byte, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for ctx.Err() == nil {
		if len(*list) > 0 {
			line := (*list)[0]
			*list = (*list)[1:]
			close(in.changed)
			in.changed = make(chan struct{})
			return line, true
		}
		if in.ended {
			break
		}
		wake := in.changed
		in.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
		}
		in.mu.Lock()
	}
	return nil, false
}

// line waits for the conversation's next line.
func (in *input) line(ctx context.Context) ([]byte, bool) {
	return in.take(ctx, &in.lines)
}

// ask puts a prompt on screen: from now until withdraw each line that
// arrives answers it.
func (in *input) ask() {
	in.change(func() { in.asking, in.answers = true, nil })
}

// answer waits for the prompt's next answer.
func (in *input) answer(ctx context.Context) ([]byte, bool) {
	return in.take(ctx, &in.answers)
}

// withdraw takes the prompt off the screen. A line that came for it and
// was not read goes, and the next line is the conversation's.
func (in *input) withdraw() {
	in.change(func() { in.asking, in.answers = false, nil })
}

// failure is the error that ended the input, if one did.
func (in *input) failure() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.err
}

// killedLines is what text mode says after a second Ctrl-C, or the
// SIGHUP or SIGTERM why names, ended a turn: what got SIGKILL and nothing
// more, then what no signal reaches.
// Satisfies: S1.13.1.
func killedLines(k runtime.Killed, name, why string) string {
	var parts []string
	if k.Engines > 0 {
		parts = append(parts, "the engine's process group")
	}
	if k.Servers > 0 {
		parts = append(parts, "Manager's tool server")
	}
	switch {
	case k.Commands == 1:
		parts = append(parts, "1 running command's process group")
	case k.Commands > 1:
		parts = append(parts, fmt.Sprintf("%d running commands' process groups", k.Commands))
	}
	what := "killed nothing: no process of the turn still ran"
	if n := len(parts); n > 0 {
		what = "killed: " + parts[n-1]
		if n > 1 {
			what = "killed: " + strings.Join(parts[:n-1], ", ") + " and " + parts[n-1]
		}
	}
	text := fmt.Sprintf("\n%s; %s ended Manager. Run manager session %s to talk again\n", what, why, name)
	if k.Running > 0 {
		text += "Manager's tool server still ran a second after its SIGKILL; the command groups it listed got theirs all the same\n"
	}
	return text + "A signal reaches no command inside a container and no process that left its command's group\n"
}

// signalName names SIGHUP, which a terminal sends as it closes, or
// SIGTERM.
func signalName(sig os.Signal) string {
	if sig == syscall.SIGHUP {
		return "SIGHUP"
	}
	return "SIGTERM"
}

// detachedInterrupted is what text mode says when Ctrl-C ends the wait for
// a turn of a detached session. The turn runs in that session's own
// process, which no signal from here reaches; the session ends the turn
// once its connection closes, and manager stop ends it too and says how.
// Satisfies: S1.13.1.
func detachedInterrupted(id, process string) string {
	stop := "find its Process ID with manager ps -q and run manager stop with it"
	if process != "" {
		stop = "run manager stop " + process
	}
	return fmt.Sprintf("interrupted: this turn runs in detached session %s, which Ctrl-C here does not reach; closing the connection asks the session to end the turn. To stop it, %s", id, stop)
}

func (o options) session() error {
	if len(o.args) != 1 || (o.detach && (o.resume != "" || o.closeID != "")) || (o.resume != "" && o.closeID != "") {
		return errors.New("use manager session ACTOR [--detach | --resume ID | --close ID] [--json | --plain] [--model PROVIDER/MODEL] [--account NAME]")
	}
	if (o.model != "" || o.account != "") && (o.json || o.detach || o.closeID != "") {
		return errors.New("--model and --account choose for a conversation in text mode; a --json client names them in each request")
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	name := o.args[0]
	// In text mode Ctrl-C ends the running turn alone, below, and with no
	// turn running it ends the session, as SIGHUP, SIGTERM and the end of
	// input do. Signals that come before the session is ready wait for it.
	ctx, cancel := context.WithCancel(context.Background())
	sigs := make(chan os.Signal, 1)
	if o.json {
		cancel()
		ctx, cancel = interrupt()
	} else {
		signal.Notify(sigs, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
		defer func() {
			signal.Stop(sigs)
			close(sigs)
		}()
	}
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	var preview strings.Builder
	// stopTurn ends the running turn; it is nil when no turn runs.
	// stopping says that Ctrl-C has already asked the running turn to end.
	var mu sync.Mutex
	var stopTurn context.CancelFunc
	stopping := false
	// Standard output holds only the answers, byte for byte as before
	// commands were shown: scripts read them. Commands, exits and the
	// meter go to standard error. pending is a line of the answer that has
	// not ended yet; a line break on standard error ends it on a terminal
	// that shows both. meter waits for the answer, so it closes the turn.
	pending, meter := false, ""
	// process is the running turn's Process, once it has started.
	process := ""
	say := func(line string) {
		if pending {
			fmt.Fprintln(os.Stderr)
			pending = false
		}
		fmt.Fprintln(os.Stderr, line)
	}
	// th draws the theme on a terminal, and is nil wherever the output
	// stays plain.
	var th *theme
	if themed(o, isTerminal, os.Getenv) {
		th = newTheme(os.Stdout, os.Stderr)
	}
	write := func(event sessionEvent) error {
		if o.json {
			// Only text mode shows commands, exits, the meter and its
			// footer. A JSON client keeps today's events and reads the
			// run's record and usage itself.
			switch event.Type {
			case "command", "exit", "meter", "footer", "record", "notice", "reply":
				return nil
			}
			return enc.Encode(event)
		}
		if th != nil {
			if event.Type == "started" {
				process = event.ProcessID
			}
			th.event(event)
			if event.Type == "result" {
				mu.Lock()
				stopTurn = nil
				mu.Unlock()
			}
			return nil
		}
		switch event.Type {
		case "started":
			process = event.ProcessID
		case "session", "closed":
			fmt.Println(event.SessionID)
		case "tool":
			say(visible(event.Tool))
		case "command":
			say(commandLine(event.Text))
		case "exit", "notice":
			say(visible(event.Text))
		case "reply":
			if c, ok := readReply(event.Text); ok {
				say(c.line())
			}
		case "meter":
			meter = event.Text
		case "delta":
			preview.WriteString(event.Text)
			fmt.Print(event.Text)
			if event.Text != "" {
				pending = !strings.HasSuffix(event.Text, "\n")
			}
		case "result":
			if preview.Len() > 0 {
				fmt.Println()
			}
			pending = false
			var answer string
			if event.Error != "" {
				fmt.Fprintln(os.Stderr, visible(refusal(event.Error, event.Cause)))
			} else if json.Unmarshal(event.Result, &answer) != nil {
				fmt.Println(string(event.Result))
			} else if answer != preview.String() {
				fmt.Println(answer)
			}
			if meter != "" {
				fmt.Fprintln(os.Stderr, meter)
			}
			preview.Reset()
			meter = ""
			// The turn ends once its meter has printed. Until then Ctrl-C
			// ends this finished turn, which changes nothing; from here on
			// it ends the session, cleanly.
			mu.Lock()
			stopTurn = nil
			mu.Unlock()
		}
		return nil
	}
	if o.closeID != "" {
		return remote(ctx, p.Dir, o.closeID, name, "close", nil, write)
	}
	id := o.resume
	var local *runtime.Session
	if id != "" {
		if err := remote(ctx, p.Dir, id, name, "attach", nil, write); err != nil {
			return err
		}
	} else {
		h, err := open(p)
		if err != nil {
			return err
		}
		id = rand.Text()
		if o.json || o.detach {
			local, err = h.Session(name, id)
		} else {
			// Only this foreground text conversation may run an Actor with
			// a host shell, whose commands start in this folder.
			folder, werr := os.Getwd()
			if werr != nil {
				return errors.New("the current folder is gone; start the session again from a folder that exists")
			}
			at := shell.NewOperator(folder, os.Getenv)
			at.Manager = o.managerWords()
			local, err = h.OperatorSession(name, id, at)
		}
		if err != nil {
			return errors.New(refusal(err.Error(), driver.CauseOf(err)))
		}
		defer func() {
			if err := local.End(); err != nil {
				th.say(visibleLines(err.Error()) + "\n")
			}
		}()
		if o.detach {
			if err := detachSession(p.Dir, name, id); err != nil {
				return err
			}
			return write(sessionEvent{Type: "session", SessionID: id})
		}
		release, err := markSession(p.Dir, name, id)
		if err != nil {
			return err
		}
		defer release()
		if o.json {
			if err := write(sessionEvent{Type: "session", SessionID: id}); err != nil {
				return err
			}
		}
	}
	stop := context.AfterFunc(ctx, func() { os.Stdin.Close() })
	defer stop()
	info, err := os.Stdin.Stat()
	interactive := !o.json && err == nil && info.Mode()&os.ModeCharDevice != 0
	// One goroutine reads standard input a line at a time, for the
	// conversation and its permission prompts alike, so that in text mode
	// a wait for a line never holds up Ctrl-C. Closing standard input does
	// not end a read already waiting on it.
	in := newInput()
	go in.read(os.Stdin, interactive)
	// read waits for the conversation's next line. In text mode the end of
	// ctx ends the wait too, and no line is taken after it. A JSON
	// client's session waits for its next line as it always has.
	read := func(ctx context.Context) ([]byte, bool) {
		if o.json {
			return in.line(context.Background())
		}
		return in.line(ctx)
	}
	watch := false
	if registry, err := runtime.Read(p.Dir); err == nil {
		for _, tool := range registry.AccessFor(name).MCP["manager"] {
			// A teammate answering a message the turn sent asks here too.
			watch = watch || tool == "request" || tool == "read" || tool == "send"
		}
	}
	// Ctrl-C ends the running turn and keeps the session. A second Ctrl-C
	// before that turn has ended kills what the turn started and ends
	// Manager at once, and so does a closed terminal's SIGHUP or a SIGTERM
	// during a turn, teammates answering its messages included. A detached
	// session's turn runs in that session's own process, which no signal
	// from here reaches, so there each Ctrl-C only ends the wait for the
	// turn, and SIGHUP or SIGTERM ends the session too. With no turn
	// running any of them ends the session, and from then on each has its
	// usual effect: Manager ends at once, however far its cleanup has got.
	// Satisfies: S1.13.1, F1.11.
	if !o.json {
		go func() {
			for sig := range sigs {
				mu.Lock()
				stop, again := stopTurn, stopping
				stopping = stop != nil && local != nil
				mu.Unlock()
				ending := sig != os.Interrupt
				switch {
				case stop == nil || ending && local == nil:
					signal.Stop(sigs)
					cancel()
					if stop != nil {
						stop()
					}
					return
				case again || ending:
					th.hold()
					why := "a second Ctrl-C"
					if ending {
						why = signalName(sig)
					}
					th.say(killedLines(runtime.KillRunning(), name, why))
					// 128 and the signal's number, the status a shell reports
					// for a command a signal ended: 130 for Ctrl-C's SIGINT,
					// 129 for SIGHUP and 143 for SIGTERM.
					number := 2
					if s, ok := sig.(syscall.Signal); ok {
						number = int(s)
					}
					os.Exit(128 + number)
				default:
					stop()
				}
			}
		}()
	}
	for {
		if interactive && th != nil {
			th.say(th.prompt())
		} else if interactive {
			fmt.Fprint(os.Stderr, name, "> ")
		}
		line, ok := read(ctx)
		if !ok && !o.json && ctx.Err() != nil {
			// Ctrl-C or SIGTERM between turns ends the session cleanly.
			if interactive {
				th.say("\n")
			}
			return nil
		}
		if !ok {
			break
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if !o.json {
			request := map[string]any{"version": 1, "request_id": "turn-" + rand.Text(), "input": map[string]string{"prompt": string(line)}}
			if o.model != "" {
				request["model"] = o.model
			}
			if o.account != "" {
				request["account"] = o.account
			}
			line, err = json.Marshal(request)
			if err != nil {
				return err
			}
		}
		invoke := func(ctx context.Context, sink eventSink) error {
			if local != nil {
				return turn(ctx, local, line, sink)
			}
			return remote(ctx, p.Dir, id, name, "turn", line, sink)
		}
		turnCtx, stop := context.WithCancel(ctx)
		mu.Lock()
		stopTurn, stopping = stop, false
		mu.Unlock()
		process = ""
		th.begin()
		if watch && (interactive || o.json) {
			pending := func() []runtime.Permission {
				r, err := runtime.Read(p.Dir)
				if err != nil {
					return nil
				}
				return r.Permissions(false)
			}
			err = permissionTurn(turnCtx, p, in, interactive, pending, invoke, write, th)
		} else {
			err = invoke(turnCtx, write)
		}
		th.end()
		mu.Lock()
		stopTurn = nil
		mu.Unlock()
		interrupted := turnCtx.Err() != nil && ctx.Err() == nil
		stop()
		if err != nil && interrupted {
			said := "interrupted"
			if local == nil {
				// A detached session's turn ends with the connection that
				// Ctrl-C closed. The session itself goes on.
				said = detachedInterrupted(id, process)
			}
			if th != nil {
				// A warning, amber, and a blank line before the next turn.
				said = th.warn(said) + "\n"
			}
			th.say(said + "\n")
			continue
		}
		if err != nil {
			return err
		}
	}
	return in.failure()
}

// managerWords is how the operator's own shell runs this Manager on this
// session's project. A host shell's command never gets MANAGER_HOME, so the
// words carry it, beside this executable and the flag that names the
// project as this command named it. Without them it is empty.
// Satisfies: S1.21.5.
func (o options) managerWords() string {
	home, err := managerHome()
	if err == nil {
		home, err = filepath.Abs(home)
	}
	exe, problem := os.Executable()
	if err != nil || problem != nil {
		return ""
	}
	return o.words(home, exe)
}

// words are managerWords for this home and executable. They go into
// Manager's one first line of a reply, so the rule is: every part put into
// them, the home, the executable and the project's name or file, is free
// of control characters, or there are no words. A control character is
// never escaped; the line that carries the words checks them again.
// Satisfies: S1.21.5.
func (o options) words(home, exe string) string {
	project, part := "--legacy", ""
	switch {
	case o.legacy:
	case o.name != "":
		project, part = "-p "+shellWord(o.name), o.name
	default:
		file, err := filepath.Abs(o.file)
		if err != nil {
			return ""
		}
		project, part = "-f "+shellWord(file), file
	}
	for _, s := range []string{home, exe, part} {
		if strings.ContainsFunc(s, unicode.IsControl) {
			return ""
		}
	}
	return "MANAGER_HOME=" + shellWord(home) + " " + shellWord(exe) + " " + project
}

// shellWord quotes s as one word for a POSIX shell.
func shellWord(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
