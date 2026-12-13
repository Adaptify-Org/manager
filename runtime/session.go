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
}

// Session opens an independent conversation on a registered model Actor.
func (h *Host) Session(name, id string) (*Session, error) {
	r, err := Read(h.home)
	if err != nil {
		return nil, err
	}
	a, ok := r.Actors[name]
	if !ok || !a.Agent.ModelTask() || !idPattern.MatchString(id) {
		return nil, errors.New("session requires a registered Codex or Claude Actor and a valid session ID")
	}
	return &Session{host: h, name: name, id: id, revision: r.Revision, instances: a.RunnerInstances}, nil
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
	res := s.host.runTask(ctx, s.name, q, nil)
	if res.Status == "succeeded" {
		project := q.Project
		s.project = &project
	}
	return res
}
