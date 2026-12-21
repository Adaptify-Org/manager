package runtime

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"manager/internal/driver"
	"manager/internal/shell"
)

// Session retains bounded conversation context while the client is alive.
// Every turn goes through normal admission, leases, MCP checks and accounting.
// The first valid request fixes the instance, even if its provider call fails.
// A turn shows the commands of its run as they start and a meter line.
// Satisfies: F1.13, S1.13.1, S1.20.1.
type Session struct {
	host      *Host
	name      string
	id        string
	revision  uint64
	mu        sync.Mutex
	stream    driver.Stream
	project   *string
	instance  *workspaceID
	instances bool
	// operator is set only for a conversation the operator holds in the
	// foreground of a terminal, in text mode.
	operator *shell.Operator
	binding  *string
	work     *workChat
}

// Session opens an independent conversation on a registered model Actor.
// An Actor with a host shell is refused here, before anything starts:
// only OperatorSession opens one for it.
func (h *Host) Session(name, id string) (*Session, error) {
	return h.session(name, id, false)
}

// OperatorSession opens a conversation the operator holds in the
// foreground of a terminal, in text mode, started in the folder at names.
// Only manager session without --json, --detach or --resume calls it, and
// it is the one way in for an Actor with a host shell. On a Claude CLI
// account the CLI keeps this conversation between turns, until End.
// Satisfies: S1.21.5, F1.13.
func (h *Host) OperatorSession(name, id string, at shell.Operator) (*Session, error) {
	s, err := h.session(name, id, true)
	if err == nil {
		s.operator = &at
		s.stream.Conversation = true
	}
	return s, err
}

// End removes what the Claude CLI stored of the session's conversation,
// once no turn runs. The caller calls it when the session ends, for any
// reason. It says what it could not remove and why.
// Satisfies: F1.13.
func (s *Session) End() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stream.End()
}

func (h *Host) session(name, id string, foreground bool) (*Session, error) {
	r, err := Read(h.home)
	if err != nil {
		return nil, err
	}
	a, ok := r.Actors[name]
	if !ok || !a.Agent.ModelTask() || !idPattern.MatchString(id) {
		return nil, errors.New("session requires a registered model Actor and a valid session ID")
	}
	if !foreground && driver.HostShell(h.home, name, a) {
		return nil, driver.Fail("host_shell_refused", "foreground")
	}
	return &Session{host: h, name: name, id: id, revision: r.Revision, instances: a.Instances}, nil
}

// SessionAt opens a conversation for an already displayed registration.
// A board conversation also pins the original inbox across every turn.
func (h *Host) SessionAt(name, id string, revision uint64, box *Inbox) (*Session, error) {
	s, err := h.Session(name, id)
	if err != nil {
		return nil, err
	}
	if s.revision != revision {
		return nil, errors.New("session_changed")
	}
	if box != nil {
		if box.host != h || box.name != name || box.revision != revision || !box.SupportsBoard() {
			return nil, noInbox
		}
		s.binding = &box.binding
	}
	return s, nil
}

// Turn accepts the same request as RunTask. Preview events are for display.
// Only the final TaskResponse is authoritative.
func (s *Session) Turn(ctx context.Context, src io.Reader, emit func(string, string)) TaskResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, valid := readTask(src)
	if !valid {
		return TaskResponse{Status: "refused", Error: "invalid_request"}
	}
	if s.work != nil {
		if q.Review != nil || q.Project != s.work.address.Project || q.WorkspaceID != s.work.address.WorkspaceID {
			return TaskResponse{Status: "refused", Error: "session_changed", RequestID: q.RequestID}
		}
		q.CaptureChanges = true
	}
	if s.instance == nil {
		if s.instances && q.WorkspaceID == "" {
			return TaskResponse{Status: "refused", Error: "workspace_required", RequestID: q.RequestID}
		}
		id := q.WorkspaceID
		s.instance = &id
		if s.instances {
			project := q.Project
			s.project = &project
		}
	}
	if *s.instance != q.WorkspaceID || s.project != nil && *s.project != q.Project {
		return TaskResponse{Status: "refused", Error: "session_changed", RequestID: q.RequestID}
	}
	if emit == nil {
		emit = func(string, string) {}
	}
	// The engine's reader and the record's reader emit at once.
	var mu sync.Mutex
	s.stream.Emit = func(kind, value string) {
		mu.Lock()
		defer mu.Unlock()
		emit(kind, value)
	}
	defer func() { s.stream.Emit = nil }()
	q.session = s
	q.apiBinding = s.binding
	res := s.host.runTask(ctx, s.name, q, nil)
	if line, footer := s.host.meterAfter(res.ProcessID); line != "" {
		s.stream.Emit("meter", line)
		s.stream.Emit("footer", footer)
	}
	if res.Status == "succeeded" {
		project := q.Project
		s.project = &project
	}
	return res
}

// meterAfter is the meter line of the ended Process with this ID, and its
// compact footer for a themed terminal: what it used and how long it
// took, as a session shows after every turn. Both are empty for a turn
// refused before a Process started.
// Satisfies: S1.13.1.
func (h *Host) meterAfter(id string) (line, footer string) {
	r, err := h.Snapshot()
	if id == "" || err != nil {
		return "", ""
	}
	return r.meters(id)
}

// meters is meterAfter on a registry already read: the Process's own
// meter, then what its replies used, apart from it, since the context
// and the cache share are the Process's alone. The themed footer gives
// the replies a line of their own: beside the lead's numbers they would
// pass 100 columns.
// Satisfies: S1.13.1.
func (r Registry) meters(id string) (line, footer string) {
	for _, p := range r.Processes {
		if p.ID == id && p.Ended != nil {
			line, footer = p.meterLine(*p.Ended), p.footer(*p.Ended)
			if t := r.teammates(id); t.replies > 0 {
				line += "; teammates: " + strings.Join(t.parts(), ", ")
				footer += "\nteammates: " + strings.Join(t.parts(), " · ")
			}
			return line, footer
		}
	}
	return "", ""
}

// followEvery is how often a session turn reads its run's record for shell
// commands to show. A quarter second is about as soon as a person at a
// terminal notices a delay, and it reads a small file four times a second
// at most.
const followEvery = 250 * time.Millisecond

// FollowEvery is followEvery for a follower outside a session, such as
// manager events --ag-ui, so both show a command as soon.
const FollowEvery = followEvery

// follow shows a session turn each shell command of its run as it starts,
// and its exit, from the run's record, which the tool server writes. It
// emits command with the command and exit with its end: exit and the
// status, or failed and the error of a call that failed or was stopped,
// and reply with each send call as it ends. The returned function shows what is left
// and returns once nothing more will be shown.
// Satisfies: S1.13.1.
func follow(record shell.Record, emit func(kind, value string)) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	var offset int64
	show := func() {
		var entries []shell.Entry
		entries, offset = record.Since(offset)
		for _, e := range entries {
			switch e.Kind {
			case "command":
				emit("command", e.Body)
			case "result":
				status, _, _ := strings.Cut(e.Body, "\n")
				emit("exit", strings.Replace(status, "=", " ", 1))
			case "error":
				emit("exit", "failed: "+e.Body)
			case "reply":
				emit("reply", e.Body)
			}
		}
	}
	go func() {
		defer close(done)
		tick := time.NewTicker(followEvery)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				show()
				return
			case <-tick.C:
				show()
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

// ChatReplay contains only the bounded successful history and its scope,
// never permissions. The terminal must reopen the original target first.
type ChatReplay struct {
	Actor, ID  string
	Revision   uint64
	Address    InboxAddress
	Work       bool
	Transcript driver.Transcript
}

func (s *Session) Replay() ChatReplay {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := ChatReplay{Actor: s.name, ID: s.id, Revision: s.revision, Work: s.work != nil, Transcript: s.stream.Transcript()}
	if s.project != nil {
		p.Address.Project = *s.project
	}
	if s.instance != nil {
		p.Address.WorkspaceID = *s.instance
	}
	return p
}

// RestoreReplay only seeds a newly validated session. It does not dispatch a turn.
func (s *Session) RestoreReplay(p ChatReplay, address InboxAddress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.instance != nil || s.name != p.Actor || s.id != p.ID || s.revision != p.Revision || (s.work != nil) != p.Work || p.Address != address || s.work != nil && s.work.address != address {
		return errors.New("session_changed")
	}
	r, err := Read(s.host.home)
	if err != nil || r.Revision != s.revision {
		return errors.New("session_changed")
	}
	binding := driver.SessionBinding(s.host.home, s.name, r.Actors[s.name])
	if err := s.stream.Restore(p.Transcript, binding); err != nil {
		return err
	}
	s.instance, s.project = &address.WorkspaceID, &address.Project
	return nil
}
