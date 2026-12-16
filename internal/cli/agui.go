package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"manager/internal/project"
	"manager/internal/shell"
	"manager/runtime"
)

// shownCommand is the most of a command's text, in bytes, that the AG-UI
// stream shows with --commands: a line or two for a person following
// along. The command stays in the run's private record, which has its own
// bound.
const shownCommand = 400

// recordGrace is how long the AG-UI stream waits, after the registry shows
// the run ended, for the record's own end entry: Manager writes that entry
// right after the registry, within milliseconds, so two seconds covers a
// loaded disk, and a run whose Manager died never writes it at all.
const recordGrace = 2 * time.Second

// aguiEvent is one event of the AG-UI protocol (Agent-User Interaction
// Protocol, 1.0): only fields AG-UI defines, and Manager's own facts under
// metadata. Every value is written by encoding/json, which escapes every
// control character, so one event is always one line.
// Satisfies: S2.6.1.
type aguiEvent struct {
	Type         string         `json:"type"`
	Timestamp    int64          `json:"timestamp,omitempty"`
	ThreadID     string         `json:"threadId,omitempty"`
	RunID        string         `json:"runId,omitempty"`
	Outcome      *aguiOutcome   `json:"outcome,omitempty"`
	Message      string         `json:"message,omitempty"`
	Code         string         `json:"code,omitempty"`
	MessageID    string         `json:"messageId,omitempty"`
	ToolCallID   string         `json:"toolCallId,omitempty"`
	ToolCallName string         `json:"toolCallName,omitempty"`
	Delta        string         `json:"delta,omitempty"`
	Content      string         `json:"content,omitempty"`
	Role         string         `json:"role,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

type aguiOutcome struct {
	Type string `json:"type"`
}

// aguiCall is a tool call whose result has not come yet.
type aguiCall struct {
	id            string
	at            time.Time
	actor, thread string
}

// aguiRun turns one Process and the entries of its run record into AG-UI
// events, in the record's order. The same Process and entries give the
// same events, however they are split across polls.
type aguiRun struct {
	run, thread, process string
	commands             bool
	calls                int
	shell                *aguiCall
	sends                []aguiCall
	// closed is set once the record's end entry is read.
	closed bool
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// started is RUN_STARTED: runId the request ID, threadId the instance ID
// when the Process has one, otherwise its Process ID.
func (s *aguiRun) started(p *runtime.Process, team string) []aguiEvent {
	s.run, s.thread, s.process = p.RequestID, p.InstanceID, p.ID
	if s.thread == "" {
		s.thread = p.ID
	}
	meta := map[string]any{"process": p.ID, "actor": p.Actor}
	if team != "" {
		meta["project"] = team
	}
	return []aguiEvent{{Type: "RUN_STARTED", Timestamp: millis(p.Started), ThreadID: s.thread, RunID: s.run, Metadata: meta}}
}

// ended is RUN_FINISHED for a run that succeeded or was stopped, and
// RUN_ERROR, with no run or thread, for any other end.
func (s *aguiRun) ended(p *runtime.Process) []aguiEvent {
	at := int64(0)
	if p.Ended != nil {
		at = millis(*p.Ended)
	}
	meta := map[string]any{"status": p.Status}
	switch p.Status {
	case "succeeded":
		return []aguiEvent{{Type: "RUN_FINISHED", Timestamp: at, ThreadID: s.thread, RunID: s.run, Outcome: &aguiOutcome{"success"}, Metadata: meta}}
	case "stopped":
		return []aguiEvent{{Type: "RUN_FINISHED", Timestamp: at, ThreadID: s.thread, RunID: s.run, Outcome: &aguiOutcome{"cancelled"}, Metadata: meta}}
	}
	e := aguiEvent{Type: "RUN_ERROR", Timestamp: at, Message: p.Failure, Metadata: meta}
	if e.Message == "" {
		e.Message = p.Status
	}
	if p.Cause != nil {
		e.Code = p.Cause.Reason
	}
	return []aguiEvent{e}
}

// open starts one tool call: START, ARGS only when the caller asked for
// command text, then END, which in AG-UI ends the arguments, not the call.
func (s *aguiRun) open(name string, at time.Time, args any, truncated bool) (aguiCall, []aguiEvent) {
	s.calls++
	call := aguiCall{id: fmt.Sprintf("%s-%d", s.process, s.calls), at: at}
	ts := millis(at)
	events := []aguiEvent{{Type: "TOOL_CALL_START", Timestamp: ts, ToolCallID: call.id, ToolCallName: name}}
	if s.commands {
		delta, _ := json.Marshal(args)
		e := aguiEvent{Type: "TOOL_CALL_ARGS", Timestamp: ts, ToolCallID: call.id, Delta: string(delta)}
		if truncated {
			e.Metadata = map[string]any{"truncated": true}
		}
		events = append(events, e)
	}
	return call, append(events, aguiEvent{Type: "TOOL_CALL_END", Timestamp: ts, ToolCallID: call.id})
}

// result is TOOL_CALL_RESULT, its message ID derived from the call's.
func (s *aguiRun) result(call aguiCall, at time.Time, content any) aguiEvent {
	text, _ := json.Marshal(content)
	return aguiEvent{Type: "TOOL_CALL_RESULT", Timestamp: millis(at), MessageID: call.id + "-result", ToolCallID: call.id, Content: string(text), Role: "tool"}
}

// cut makes a command valid UTF-8, each run of invalid bytes one U+FFFD,
// then shortens it to at most shownCommand bytes at a character boundary
// and reports whether it shortened it. So what a consumer decodes is at
// most shownCommand bytes of valid UTF-8.
func cut(command string) (string, bool) {
	command = strings.ToValidUTF8(command, "\uFFFD")
	if len(command) <= shownCommand {
		return command, false
	}
	n := shownCommand
	for n > 0 && !utf8.RuneStart(command[n]) {
		n--
	}
	return command[:n], true
}

// shellResult reads a shell call's recorded answer: its exit status, null
// for a command stopped at its deadline or a call that failed, and the
// size of the answer the agent saw after the status line. No text of it
// leaves.
func shellResult(e shell.Entry) (*int, int) {
	if e.Kind == "error" {
		return nil, 0
	}
	status, rest, ok := strings.Cut(e.Body, "\n")
	word, found := strings.CutPrefix(status, "exit=")
	if !found {
		return nil, len(e.Body)
	}
	if !ok {
		rest = ""
	}
	n, err := strconv.Atoi(word)
	if err != nil {
		return nil, len(rest)
	}
	return &n, len(rest)
}

// entries turns record entries into tool call events: a shell command as
// it starts and as it ends, a send as it starts and as it ends. Other
// entries carry no call.
func (s *aguiRun) entries(entries []shell.Entry) []aguiEvent {
	var events []aguiEvent
	for _, e := range entries {
		switch e.Kind {
		case "command":
			command, truncated := cut(e.Body)
			call, opened := s.open("manager.shell", e.At, struct {
				Command string `json:"command"`
			}{command}, truncated)
			s.shell = &call
			events = append(events, opened...)
		case "result", "error":
			if s.shell == nil {
				continue
			}
			exit, size := shellResult(e)
			events = append(events, s.result(*s.shell, e.At, struct {
				Exit     *int   `json:"exit"`
				Duration *int64 `json:"duration_ms"`
				Output   int    `json:"output_bytes"`
			}{exit, duration(s.shell.at, e.At), size}))
			s.shell = nil
		case "send":
			var to struct{ Actor, Thread string }
			if json.Unmarshal([]byte(e.Body), &to) != nil {
				continue
			}
			call, opened := s.open("manager.send", e.At, sendArgs{to.Actor, to.Thread}, false)
			call.actor, call.thread = to.Actor, to.Thread
			s.sends = append(s.sends, call)
			events = append(events, opened...)
		case "reply":
			var reply struct {
				Actor, Thread, Status, Process string
				MS                             int64
			}
			if json.Unmarshal([]byte(e.Body), &reply) != nil {
				continue
			}
			var call aguiCall
			i := 0
			for i < len(s.sends) && (s.sends[i].actor != reply.Actor || s.sends[i].thread != reply.Thread) {
				i++
			}
			if i < len(s.sends) {
				call = s.sends[i]
				s.sends = append(s.sends[:i], s.sends[i+1:]...)
			} else {
				// A record written before sends had a start entry: the
				// call started its measured duration before its end.
				var opened []aguiEvent
				call, opened = s.open("manager.send", e.At.Add(-time.Duration(reply.MS)*time.Millisecond), sendArgs{reply.Actor, reply.Thread}, false)
				events = append(events, opened...)
			}
			events = append(events, s.result(call, e.At, struct {
				Status   string `json:"status"`
				Duration int64  `json:"duration_ms"`
				Process  string `json:"process,omitempty"`
			}{reply.Status, reply.MS, reply.Process}))
		case "end":
			s.closed = true
		}
	}
	return events
}

type sendArgs struct {
	Actor  string `json:"actor"`
	Thread string `json:"thread,omitempty"`
}

func duration(from, to time.Time) *int64 {
	if from.IsZero() || to.IsZero() {
		return nil
	}
	ms := to.Sub(from).Milliseconds()
	return &ms
}

// aguiFound is one Process of the request as one poll found it, the
// project that holds it and that project's home.
type aguiFound struct {
	process    *runtime.Process
	team, home string
}

// historyUnreadable is the error word of the RUN_ERROR that ends a started
// stream when Process history no longer shows its Process.
const historyUnreadable = "history_unreadable"

// followAGUI writes the AG-UI stream of one run: it waits for the
// Process, replays its record from the start and follows it until the run
// ends or ctx does. It reads only; find returns every Process of the
// request it sees, none yet or several. Before RUN_STARTED a read error
// or a request ID two Processes share writes nothing and is returned.
// After it the stream follows that one Process, in that one project,
// whatever appears later, and every end but ctx's writes RUN_FINISHED or
// RUN_ERROR last.
// Satisfies: S2.6.1.
func followAGUI(ctx context.Context, find func() ([]aguiFound, error), commands bool, write func(aguiEvent) error, every time.Duration) error {
	var s *aguiRun
	var pinned aguiFound
	var record shell.Record
	var offset int64
	var grace <-chan time.Time
	emit := func(events []aguiEvent) error {
		for _, e := range events {
			if err := write(e); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		all, err := find()
		var found aguiFound
		if s == nil {
			if err != nil {
				return err
			}
			if len(all) > 1 {
				return errors.New("ambiguous ID, select one project with -p or -f")
			}
			if len(all) == 1 {
				found = all[0]
				pinned = found
				s = &aguiRun{commands: commands}
				if err := emit(s.started(found.process, found.team)); err != nil {
					return err
				}
			}
		} else {
			for _, f := range all {
				if f.home == pinned.home && f.process.ID == pinned.process.ID {
					found = f
				}
			}
			if found.process == nil {
				if err == nil {
					err = errors.New("the Process left Process history")
				}
				return errors.Join(emit([]aguiEvent{{Type: "RUN_ERROR", Timestamp: time.Now().UnixMilli(), Message: historyUnreadable}}), err)
			}
			pinned = found
		}
		if p := found.process; p != nil {
			if !record.Kept() {
				record = shell.Find(found.home, p.ID, p.Started)
			}
			var entries []shell.Entry
			entries, offset = record.Since(offset)
			if err := emit(s.entries(entries)); err != nil {
				return err
			}
			if p.Ended != nil {
				if grace == nil {
					grace = time.After(recordGrace)
				}
				over := false
				select {
				case <-grace:
					over = true
				default:
				}
				if !record.Kept() || s.closed || over {
					return emit(s.ended(p))
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

// followRun is manager events --request-id ID --ag-ui [--commands]. It finds
// the Process as events does, in the selected project or across the
// Manager home, and refuses a request ID two Processes share.
// Satisfies: S2.6.1.
func (o options) followRun() error {
	if !runtime.ValidRequestID(o.request) {
		return errors.New("invalid request ID")
	}
	find := func() ([]aguiFound, error) {
		var found []aguiFound
		err := o.snapshots(func(team project.Project, r runtime.Registry) {
			for i := range r.Processes {
				if r.Processes[i].RequestID == o.request {
					p := r.Processes[i]
					found = append(found, aguiFound{&p, team.Name, team.Dir})
				}
			}
		})
		return found, err
	}
	ctx, cancel := interrupt()
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return followAGUI(ctx, find, o.commands, func(e aguiEvent) error { return enc.Encode(e) }, runtime.FollowEvery)
}
