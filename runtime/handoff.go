package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"manager/internal/driver"
	"manager/internal/shell"
)

// The application supplies the successful process, the source runner's
// original workspace ID and the exact change it received. These fields
// never enter model input or the tools offered to a peer.
// Satisfies: S1.21.1.
type review struct {
	ProcessID   string      `json:"process_id"`
	WorkspaceID workspaceID `json:"workspace_id"`
	ChangeID    string      `json:"change_id"`
}

type handoff struct {
	Binding   string `json:"binding,omitempty"`
	Source    string `json:"source,omitempty"`
	ChangeID  string `json:"change_id,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Opened    bool   `json:"opened,omitempty"`
}

var handoffUnavailable = errors.New("handoff_unavailable")

func (h *Host) authorizeHandoff(ctx context.Context, r Registry, name string, q taskRequest, from *messenger) (*handoff, bool) {
	if q.VerifyChanges && q.Review == nil {
		return nil, false
	}
	if q.Previous != "" && (!q.CaptureChanges || !workspacePattern.MatchString(q.Previous)) {
		return nil, false
	}
	if !q.CaptureChanges && q.Review == nil {
		return nil, true
	}
	a := r.Actors[name]
	// A session turn captures like a one-shot task. It never reviews.
	if from != nil || q.session != nil && q.Review != nil || q.Project == "" || q.WorkspaceID == "" || !a.RunnerInstances ||
		!slices.Contains(r.AccessFor(name).MCP["manager"], "shell") {
		return nil, false
	}
	c, ok := driver.Shell(h.home, name, q.Project, q.WorkspaceID.scope(), a)
	if !ok || c.Binding() == "" {
		return nil, false
	}
	// Refuse a wrong previous change before reserving a Process: a failed
	// turn would make the runner's last change stale for its reviewers.
	// The new lease confirms the change again before the provider starts.
	if q.Previous != "" {
		if change, err := c.Capture(ctx); err != nil || change.ID != q.Previous {
			return nil, false
		}
	}
	state := &handoff{Binding: c.Binding()}
	if q.Review != nil {
		if q.CaptureChanges || q.source(r, name) == nil {
			return nil, false
		}
		state.Source = q.Review.ProcessID
	}
	return state, true
}

// Only the latest process of the supplied runner can be the source.
// An intervening turn invalidates the reference even if it failed.
func (q taskRequest) source(r Registry, target string) *Process {
	ref := q.Review
	if ref == nil || !ValidProcessID(ref.ProcessID) || !workspacePattern.MatchString(ref.ChangeID) || ref.WorkspaceID == "" {
		return nil
	}
	dst := r.Actors[target]
	src := taskRequest{Project: q.Project, WorkspaceID: ref.WorkspaceID}
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := &r.Processes[i]
		if p.ID != ref.ProcessID {
			continue
		}
		a := r.Actors[p.Actor]
		if p.Status != "succeeded" || p.Revision != r.Revision || p.Project != q.Project ||
			p.From != "" || p.RunnerID == "" || p.RunnerID != src.runnerID(p.Actor, a) ||
			p.RunnerID == q.runnerID(target, dst) || a.Identity != dst.Identity || a.Agent.Driver != dst.Agent.Driver ||
			p.Handoff == nil || !p.Handoff.Opened || p.Handoff.Source != "" || p.Handoff.ChangeID != ref.ChangeID {
			return nil
		}
		for _, later := range r.Processes[i+1:] {
			if later.RunnerID == p.RunnerID {
				return nil
			}
		}
		return p
	}
	return nil
}

func (p Process) shellBinding(home string) (shell.Config, bool) {
	config, ok := driver.Shell(home, p.Actor, p.Project, p.WorkspaceScope, p.Definition)
	if config.TerminalKey != p.TerminalBinding {
		return shell.Config{}, false
	}
	if p.Handoff == nil {
		return config, ok
	}
	if !ok || p.Handoff.Binding == "" || config.Binding() != p.Handoff.Binding {
		return shell.Config{}, false
	}
	if p.Handoff.Source != "" {
		config = config.Review(p.ID)
	}
	return config, true
}

// shellTool returns the shell of a model task's Process whose tools
// include it. A session turn decides from it whether a run record replaces
// the replay, and admission wires the record from it.
func (p Process) shellTool(home string, tools []string) (shell.Config, bool) {
	config, ok := p.shellBinding(home)
	return config, ok && slices.Contains(tools, "shell")
}

// Provider telemetry alone cannot establish that the review copy opened.
func (m messenger) markOpened() error {
	return m.host.locked(func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p == nil || p.Handoff == nil {
			return unavailable
		}
		p.Handoff.Opened = true
		return m.host.save(r)
	})
}

func (h *Host) stageReview(ctx context.Context, name, id string, q taskRequest, res *TaskResponse) (func(), error) {
	r, err := h.Snapshot()
	p, source := r.live(name, id), q.source(r, name)
	if err != nil || p == nil || source == nil || p.Revision != r.Revision {
		return nil, handoffUnavailable
	}
	src, ok := driver.Shell(h.home, source.Actor, q.Project, q.Review.WorkspaceID.scope(), source.Definition)
	dst, ready := p.shellBinding(h.home)
	if !ok || !ready || !slices.Contains(r.AccessFor(source.Actor).MCP["manager"], "shell") ||
		src.Checkout.Root != dst.Checkout.Root || src.Checkout.Branch != dst.Checkout.Branch {
		return nil, handoffUnavailable
	}
	change, err := src.Capture(ctx)
	if err != nil || change.ID != q.Review.ChangeID {
		return nil, handoffUnavailable
	}
	if q.VerifyChanges {
		// The fixed checks run the project's tests, which take as long as
		// they take, so they get the task's own time, none without one.
		checks, cancel := ctx, context.CancelFunc(func() {})
		if limit := r.Timeout(name); limit > 0 {
			checks, cancel = context.WithTimeout(ctx, limit)
		}
		res.Candidate, res.Checks = dst.Check(checks, change)
		cancel()
	}
	return dst.Stage(ctx, change)
}

// Do the filesystem work outside the registry lock and inside the process
// lease. Never start the recipient on a fallback copy. A failed export
// preserves the sender's answer and signals an incomplete handoff.
// Satisfies: S1.21.1.
func taskWithHandoff(ctx context.Context, h *Host, name string, q taskRequest, res *TaskResponse, run func() (json.RawMessage, error)) (json.RawMessage, error) {
	if q.Previous != "" {
		r, err := h.Snapshot()
		p := r.live(name, res.ProcessID)
		if err != nil || p == nil || p.Revision != r.Revision {
			return nil, handoffUnavailable
		}
		config, ok := p.shellBinding(h.home)
		change, err := config.Capture(ctx)
		if !ok || err != nil || change.ID != q.Previous {
			return nil, handoffUnavailable
		}
	}
	if q.Review != nil {
		cleanup, err := h.stageReview(ctx, name, res.ProcessID, q, res)
		if err != nil {
			return nil, handoffUnavailable
		}
		defer cleanup()
	}
	result, err := run()
	if err != nil || !q.CaptureChanges && q.Review == nil {
		return result, err
	}
	r, err := h.Snapshot()
	p := r.live(name, res.ProcessID)
	if err != nil || ctx.Err() != nil || p == nil || p.Revision != r.Revision || p.Handoff == nil {
		return nil, handoffUnavailable
	}
	config, ok := p.shellBinding(h.home)
	if q.Review != nil {
		if !ok || !p.Handoff.Opened {
			return nil, errors.New("review_incomplete")
		}
		res.ChangeID = q.Review.ChangeID
	} else if !p.Handoff.Opened {
		res.ChangeID = "none"
	} else if change, err := config.Capture(ctx); ok && err == nil {
		res.ChangeID = change.ID
	} else {
		res.ChangeID = "unavailable"
	}
	return result, nil
}

// CandidateResponse answers manager candidate in one JSON object. On
// success it holds the candidate, its base commit and the bytes written.
// Satisfies: S1.21.2.
type CandidateResponse struct {
	Status    string `json:"status"`
	Candidate string `json:"candidate,omitempty"`
	Base      string `json:"base,omitempty"`
	Bytes     int64  `json:"bytes,omitempty"`
	Error     string `json:"error,omitempty"`
}

// HandOver writes the bundle of a candidate that a succeeded review
// recorded to a new file outside the Manager home. A failed or stopped
// review records none, so a bundle it left on disk is never handed over.
func HandOver(managerHome, home, candidate, file string) CandidateResponse {
	res := CandidateResponse{Status: "refused"}
	root, err := os.Stat(managerHome)
	r, problem := Read(home)
	if err != nil || problem != nil || !root.IsDir() {
		res.Error = "registry_unavailable"
		return res
	}
	if !r.recorded(candidate) {
		res.Error = "candidate_unavailable"
		return res
	}
	bundle, err := shell.OpenCandidate(home, candidate)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer bundle.Close()
	n, err := bundle.Save(file, root)
	if err != nil {
		res.Error = err.Error()
		if res.Error == "write_failed" {
			res.Status = "failed"
		}
		return res
	}
	return CandidateResponse{Status: "succeeded", Candidate: candidate, Base: bundle.Base, Bytes: n}
}

// merged lists, newest first, the candidates that succeeded reviews
// recorded for changes of p's instance: changes captured by a task of the
// same runner, project and Actor. A task's end clears its handoff binding,
// so the runner ID links them. Git proves which one, if any, a copy holds.
func (r Registry) merged(p Process) []string {
	if p.RunnerID == "" {
		return nil
	}
	var candidates []string
	for _, review := range slices.Backward(r.Processes) {
		if review.Handoff == nil || review.Handoff.Source == "" || !r.recorded(review.Handoff.Candidate) {
			continue
		}
		i := slices.IndexFunc(r.Processes, func(source Process) bool { return source.ID == review.Handoff.Source })
		if i >= 0 && r.Processes[i].RunnerID == p.RunnerID && r.Processes[i].Project == p.Project && r.Processes[i].Actor == p.Actor {
			candidates = append(candidates, review.Handoff.Candidate)
		}
	}
	return candidates
}

func (r Registry) recorded(candidate string) bool {
	return candidate != "" && slices.ContainsFunc(r.Processes, func(p Process) bool {
		return p.Status == "succeeded" && p.Handoff != nil && p.Handoff.Source != "" && p.Handoff.Candidate == candidate
	})
}
