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
	"strings"

	"manager/runtime"
)

// A JSON client submits one ordinary Manager request per line. Only a
// result concludes a turn. In text mode Manager generates the request ID.
// Satisfies: F1.13.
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
		case "delta", "message":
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

func (o options) session() error {
	if len(o.args) != 1 || (o.detach && (o.resume != "" || o.closeID != "")) || (o.resume != "" && o.closeID != "") {
		return errors.New("use manager session ACTOR [--detach | --resume ID | --close ID] [--json]")
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	name := o.args[0]
	ctx, cancel := interrupt()
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	var preview strings.Builder
	write := func(event sessionEvent) error {
		if o.json {
			return enc.Encode(event)
		}
		switch event.Type {
		case "session", "closed":
			fmt.Println(event.SessionID)
		case "tool":
			fmt.Fprintln(os.Stderr, event.Tool)
		case "delta":
			preview.WriteString(event.Text)
			fmt.Print(event.Text)
		case "result":
			if preview.Len() > 0 {
				fmt.Println()
			}
			var answer string
			if event.Error != "" {
				fmt.Fprintln(os.Stderr, event.Error)
			} else if json.Unmarshal(event.Result, &answer) != nil {
				fmt.Println(string(event.Result))
			} else if answer != preview.String() {
				fmt.Println(answer)
			}
			preview.Reset()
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
		local, err = h.Session(name, id)
		if err != nil {
			return err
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
			line, err = json.Marshal(map[string]any{"version": 1, "request_id": "turn-" + rand.Text(), "input": map[string]string{"prompt": string(line)}})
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
		if watch && (interactive || o.json) {
			err = permissionTurn(ctx, p, scanner, interactive, invoke, write)
		} else {
			err = invoke(ctx, write)
		}
		if err != nil {
			return err
		}
	}
	return scanner.Err()
}
