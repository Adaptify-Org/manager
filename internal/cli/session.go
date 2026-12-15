package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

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
		case "delta", "message", "command", "exit", "meter":
			event.Text = value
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

// refusal is the line text mode shows for a refused or failed turn: the
// code, and for an Actor with a host shell its reason and what to do
// instead.
// Satisfies: S1.21.5.
func refusal(code string, cause *driver.Cause) string {
	if code != "host_shell_refused" || cause == nil {
		return code
	}
	return code + cause.Text() + ": " + hostShellNext[cause.Reason]
}

// commandLine shows a shell command on one line: its first line and how
// many more it has. The run's record holds it whole.
// Satisfies: S1.13.1.
func commandLine(command string) string {
	first, rest, more := strings.Cut(strings.TrimRight(command, "\n"), "\n")
	if !more {
		return "$ " + first
	}
	if n := strings.Count(rest, "\n") + 1; n > 1 {
		return fmt.Sprintf("$ %s (+%d more lines)", first, n)
	}
	return "$ " + first + " (+1 more line)"
}

func (o options) session() error {
	if len(o.args) != 1 || (o.detach && (o.resume != "" || o.closeID != "")) || (o.resume != "" && o.closeID != "") {
		return errors.New("use manager session ACTOR [--detach | --resume ID | --close ID] [--json] [--model PROVIDER/MODEL] [--account NAME]")
	}
	if (o.model != "" || o.account != "") && (o.json || o.detach || o.closeID != "") {
		return errors.New("--model and --account choose for a conversation in text mode; a --json client names them in each request")
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	name := o.args[0]
	// In text mode Ctrl-C ends the running turn alone, below. SIGTERM and
	// the end of input end the session.
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	if o.json {
		cancel()
		ctx, cancel = interrupt()
	}
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	var preview strings.Builder
	// pending is a line of the answer on stdout that has not ended yet.
	// meter waits for the answer, so it closes the turn.
	pending, meter := false, ""
	say := func(line string) {
		if pending {
			fmt.Println()
			pending = false
		}
		fmt.Fprintln(os.Stderr, line)
	}
	write := func(event sessionEvent) error {
		if o.json {
			// Only text mode shows commands, exits and the meter. A JSON
			// client keeps today's events and reads the run's record and
			// usage itself.
			switch event.Type {
			case "command", "exit", "meter":
				return nil
			}
			return enc.Encode(event)
		}
		switch event.Type {
		case "session", "closed":
			fmt.Println(event.SessionID)
		case "tool":
			say(event.Tool)
		case "command":
			say(commandLine(event.Text))
		case "exit":
			say(event.Text)
		case "meter":
			meter = event.Text
		case "delta":
			preview.WriteString(event.Text)
			fmt.Print(event.Text)
			if event.Text != "" {
				pending = !strings.HasSuffix(event.Text, "\n")
			}
		case "result":
			if pending {
				fmt.Println()
				pending = false
			}
			var answer string
			if event.Error != "" {
				fmt.Fprintln(os.Stderr, refusal(event.Error, event.Cause))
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
			local, err = h.OperatorSession(name, id, shell.NewOperator(folder, os.Getenv))
		}
		if err != nil {
			return errors.New(refusal(err.Error(), driver.CauseOf(err)))
		}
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
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), (1<<20)+1)
	info, err := os.Stdin.Stat()
	interactive := !o.json && err == nil && info.Mode()&os.ModeCharDevice != 0
	watch := false
	if registry, err := runtime.Read(p.Dir); err == nil {
		for _, tool := range registry.AccessFor(name).MCP["manager"] {
			watch = watch || tool == "request" || tool == "read"
		}
	}
	// Ctrl-C ends the running turn and keeps the session. Between turns it
	// says how to end the session.
	var mu sync.Mutex
	var stopTurn context.CancelFunc
	if !o.json {
		ints := make(chan os.Signal, 1)
		signal.Notify(ints, os.Interrupt)
		defer func() {
			signal.Stop(ints)
			close(ints)
		}()
		go func() {
			for range ints {
				mu.Lock()
				stop := stopTurn
				mu.Unlock()
				if stop != nil {
					stop()
					continue
				}
				fmt.Fprintln(os.Stderr, "\nCtrl-C ends a running turn; the end of input (Ctrl-D) ends the session.")
				if interactive {
					fmt.Fprint(os.Stderr, name, "> ")
				}
			}
		}()
	}
	for {
		if interactive {
			fmt.Fprint(os.Stderr, name, "> ")
		}
		if !scanner.Scan() {
			break
		}
		line := scanner.Bytes()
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
		stopTurn = stop
		mu.Unlock()
		if watch && (interactive || o.json) {
			err = permissionTurn(turnCtx, p, scanner, interactive, invoke, write)
		} else {
			err = invoke(turnCtx, write)
		}
		mu.Lock()
		stopTurn = nil
		mu.Unlock()
		interrupted := turnCtx.Err() != nil && ctx.Err() == nil
		stop()
		if err != nil && interrupted {
			// A detached session's turn ends with the connection that
			// Ctrl-C closed. The session itself goes on.
			fmt.Fprintln(os.Stderr, "interrupted")
			continue
		}
		if err != nil {
			return err
		}
	}
	return scanner.Err()
}
