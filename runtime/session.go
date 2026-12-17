package runtime

import (
	"context"
	"errors"
	"io"
	"sync"

	"manager/internal/driver"
)

// Session retains bounded conversation context while the client is alive.
// Every turn goes through normal admission, leases, MCP checks and accounting.
// The first valid request fixes the runner, even if its provider call fails.
// Satisfies: F1.13, S1.20.1.
type Session struct {
	host      *Host
	name      string
	id        string
	revision  uint64
	mu        sync.Mutex
	stream    driver.Stream
	project   *string
	runner    *workspaceID
	instances bool
	binding   *string
	work      *workChat
}

// Session opens an independent conversation on a registered model Actor.
func (h *Host) Session(name, id string) (*Session, error) {
	r, err := Read(h.home)
	if err != nil {
		return nil, err
	}
	a, ok := r.Actors[name]
	if !ok || !a.Agent.ModelTask() || !idPattern.MatchString(id) {
		return nil, errors.New("session requires a registered model Actor and a valid session ID")
	}
	return &Session{host: h, name: name, id: id, revision: r.Revision, instances: a.RunnerInstances}, nil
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
	if s.runner == nil {
		if s.instances && q.WorkspaceID == "" {
			return TaskResponse{Status: "refused", Error: "workspace_required", RequestID: q.RequestID}
		}
		id := q.WorkspaceID
		s.runner = &id
		if s.instances {
			project := q.Project
			s.project = &project
		}
	}
	if *s.runner != q.WorkspaceID || s.project != nil && *s.project != q.Project {
		return TaskResponse{Status: "refused", Error: "session_changed", RequestID: q.RequestID}
	}
	if emit == nil {
		emit = func(string, string) {}
	}
	s.stream.Emit = emit
	defer func() { s.stream.Emit = nil }()
	q.session = s
	q.apiBinding = s.binding
	res := s.host.runTask(ctx, s.name, q, nil)
	if res.Status == "succeeded" {
		project := q.Project
		s.project = &project
	}
	return res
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
	if s.runner != nil {
		p.Address.WorkspaceID = *s.runner
	}
	return p
}

// RestoreReplay only seeds a newly validated session. It does not dispatch a turn.
func (s *Session) RestoreReplay(p ChatReplay, address InboxAddress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runner != nil || s.name != p.Actor || s.id != p.ID || s.revision != p.Revision || (s.work != nil) != p.Work || p.Address != address || s.work != nil && s.work.address != address {
		return errors.New("session_changed")
	}
	r, err := Read(s.host.home)
	if err != nil || r.Revision != s.revision {
		return errors.New("session_changed")
	}
	binding := driver.ResidentBinding(s.host.home, s.name, r.Actors[s.name])
	if err := s.stream.Restore(p.Transcript, binding); err != nil {
		return err
	}
	s.runner, s.project = &address.WorkspaceID, &address.Project
	return nil
}
