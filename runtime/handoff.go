package runtime

import (
	"context"
	"encoding/json"
	"errors"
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
	AllowSplit bool   `json:"allow_split,omitempty"`
	Binding    string `json:"binding,omitempty"`
	Source     string `json:"source,omitempty"`
	ChangeID   string `json:"change_id,omitempty"`
	Opened     bool   `json:"opened,omitempty"`
}

var handoffUnavailable = errors.New("handoff_unavailable")

func (h *Host) authorizeHandoff(r Registry, name string, q taskRequest, from *messenger) (*handoff, bool) {
	if q.branch != nil {
		return q.branch.authorize(&r, name, q)
	}
	if q.AllowSplit && !q.CaptureChanges {
		return nil, false
	}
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
	if from != nil || q.Project == "" || q.WorkspaceID == "" || !a.RunnerInstances ||
		!slices.Contains(r.AccessFor(name).MCP["manager"], "shell") {
		return nil, false
	}
	c, ok := driver.Shell(h.home, name, q.Project, q.WorkspaceID.scope(), a)
	if !ok || c.Binding() == "" {
		return nil, false
	}
	// Never allow disposable review tasks to enter conversation history.
	if q.session != nil && (q.session.work == nil || q.Review != nil || q.session.work.binding != c.Binding()) {
		return nil, false
	}
	state := &handoff{Binding: c.Binding(), AllowSplit: q.AllowSplit}
	if q.AllowSplit {
		if _, ok := h.splitPeer(&r, name, q.Project, c, q.WorkspaceID.scope()); !ok {
			return nil, false
		}
	}
	if q.Review != nil {
		if _, ok := h.reviewSource(r, name, q, c); q.CaptureChanges || !ok {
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
			p.RunnerID == q.runnerID(target, dst) ||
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

// Crossing a native provider boundary requires reciprocal, project-specific
// grants. Check both profiles at admission and again before staging. Never
// accept a peer name, repository or branch from a review request.
func (h *Host) reviewSource(r Registry, name string, q taskRequest, dst shell.Config) (shell.Config, bool) {
	source := q.source(r, name)
	if source == nil || !slices.Contains(r.AccessFor(source.Actor).MCP["manager"], "shell") {
		return shell.Config{}, false
	}
	src, ok := driver.Shell(h.home, source.Actor, q.Project, q.Review.WorkspaceID.scope(), source.Definition)
	if !ok || src.Binding() == "" || src.Checkout.Root != dst.Checkout.Root || src.Checkout.Branch != dst.Checkout.Branch {
		return shell.Config{}, false
	}
	a, b := source.Definition, r.Actors[name]
	if a.Identity == b.Identity && a.Agent.Driver == b.Agent.Driver {
		return src, true
	}
	return src, src.Checkout.ReviewPeer == name && dst.Checkout.ReviewPeer == source.Actor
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
	p := r.live(name, id)
	if err != nil || p == nil || p.Revision != r.Revision {
		return nil, handoffUnavailable
	}
	dst, ready := p.shellBinding(h.home)
	src, ok := h.reviewSource(r, name, q, dst)
	if !ok || !ready {
		return nil, handoffUnavailable
	}
	// Finished Processes discard their binding. The change ID includes the
	// binding, base, staged tree and patch, so recapture must match exactly.
	change, err := src.Capture(ctx)
	if err != nil || change.ID != q.Review.ChangeID {
		return nil, handoffUnavailable
	}
	if q.VerifyChanges {
		res.Candidate, res.Checks = dst.Check(ctx, change)
	}
	return dst.Stage(ctx, change)
}

// Do the filesystem work outside the registry lock and inside the process
// lease. Never start the recipient on a fallback copy. A failed export
// preserves the sender's answer and signals an incomplete handoff.
// Satisfies: S1.21.1.
func taskWithHandoff(ctx context.Context, h *Host, name string, q taskRequest, res *TaskResponse, run func() (json.RawMessage, error)) (json.RawMessage, error) {
	if q.branch != nil {
		return q.branch.run(ctx, h, name, res.ProcessID, run)
	}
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
