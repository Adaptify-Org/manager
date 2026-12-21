package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"manager/internal/driver"
	"manager/internal/services"
	"manager/internal/shell"
)

// The application supplies the successful process, the source instance's
// original workspace ID and the exact change it received. These fields
// never enter model input or the tools offered to a peer.
// Satisfies: S1.21.1.
type review struct {
	ProcessID   string      `json:"process_id"`
	WorkspaceID workspaceID `json:"workspace_id"`
	ChangeID    string      `json:"change_id"`
	// sender is set only by a send that names a change: the Actor whose
	// message the source Process answered. No request can set it, so an
	// application's own review of a reply stays refused.
	sender string
}

// handoff records a capture or review on its Process. Checks keeps the
// word a succeeded review answered beside its candidate, so history and
// trace show a candidate whose gate did not run as not_run, and Gate what
// its gate did. A send's review whose gate failed keeps both too.
type handoff struct {
	AllowSplit bool           `json:"allow_split,omitempty"`
	Binding    string         `json:"binding,omitempty"`
	Source     string         `json:"source,omitempty"`
	ChangeID   string         `json:"change_id,omitempty"`
	Candidate  string         `json:"candidate,omitempty"`
	Checks     string         `json:"checks,omitempty"`
	Gate       *services.Gate `json:"gate,omitempty"`
	Opened     bool           `json:"opened,omitempty"`
}

// errGateFailed ends a send's review whose gate failed before its
// reviewer starts.
var errGateFailed = errors.New("checks_failed")

// errGateStopped ends a review whose task was stopped, or whose Manager
// ended, while its gate ran, as a stopped engine ends its task: with the
// engine's word, so that a stop ends the Process stopped and not
// checks_failed, on either route, with no candidate.
var errGateStopped = errors.New("interrupted")

// errGateTimeout ends a review whose gate used the task's deadline up, as
// a turn past its deadline ends: with timeout. The task keeps what its
// gate did, as a send's failed gate does.
var errGateTimeout = errors.New("timeout")

// GatePath names the private file that keeps all a review's gate wrote,
// up to its bound, beside the Process's engine file in the project's
// folder of the Manager home. manager trace names it.
func GatePath(home, id string) string {
	if !ValidProcessID(id) {
		return ""
	}
	return filepath.Join(home, id+".gate")
}

func (h *Host) authorizeHandoff(ctx context.Context, r Registry, name string, q taskRequest, from *messenger) (*handoff, error) {
	if q.branch != nil {
		state, ok := q.branch.authorize(&r, name, q)
		if !ok {
			return nil, handoffFailed("request")
		}
		return state, nil
	}
	if q.AllowSplit && !q.CaptureChanges {
		return nil, handoffFailed("request")
	}
	if q.VerifyChanges && q.Review == nil {
		return nil, handoffFailed("request")
	}
	if q.Previous != "" && (!q.CaptureChanges || !workspacePattern.MatchString(q.Previous)) {
		return nil, handoffFailed("request")
	}
	if !q.CaptureChanges && q.Review == nil {
		return nil, nil
	}
	a := r.Actors[name]
	// A reply in a copy has an instance of its own, from its sender and
	// thread.
	if from != nil && q.copy == nil || !a.Instances && q.copy == nil || !slices.Contains(r.AccessFor(name).MCP["manager"], "shell") {
		return nil, handoffFailed("unsupported")
	}
	// A session turn captures like a one-shot task. It never reviews.
	if q.session != nil && q.Review != nil || q.Project == "" || q.WorkspaceID == "" || q.CaptureChanges && q.Review != nil {
		return nil, handoffFailed("request")
	}
	c, ok := driver.Shell(h.home, name, q.Project, q.WorkspaceID.scope(), a)
	if !ok || c.Binding() == "" {
		return nil, handoffFailed("unsupported")
	}
	// Refuse a wrong previous change before reserving a Process: a failed
	// turn would make the instance's last change stale for its reviewers.
	// The new lease confirms the change again before the provider starts.
	if q.Previous != "" {
		if err := captured(ctx, c, q.Previous); err != nil {
			return nil, err
		}
	}
	// A work chat captures only on the copy it was opened on. A review in
	// any session was refused above, so no disposable review task enters
	// conversation history.
	// An ordinary session captures like a one-shot task but cannot grant
	// itself a helper: only a work chat may split.
	if q.session != nil && (q.session.work == nil && q.AllowSplit || q.session.work != nil && q.session.work.binding != c.Binding()) {
		return nil, handoffFailed("request")
	}
	state := &handoff{Binding: c.Binding(), AllowSplit: q.AllowSplit}
	if q.AllowSplit {
		if _, ok := h.splitPeer(&r, name, q.Project, c, q.WorkspaceID.scope()); !ok {
			return nil, handoffFailed("unsupported")
		}
	}
	if q.Review != nil {
		// Another Identity's or client's change is unknown here unless both
		// profiles name each other as review peers for this project.
		if _, ok := h.reviewSource(r, name, q, c); !ok {
			return nil, handoffFailed("unknown_change")
		}
		state.Source = q.Review.ProcessID
	}
	return state, nil
}

// captured confirms that a copy's latest change is the one named.
func captured(ctx context.Context, c shell.Config, id string) error {
	change, err := c.Capture(ctx)
	if err != nil {
		return handoffFailed("copy_failed")
	}
	if change.ID != id {
		return handoffFailed("stale")
	}
	return nil
}

// Only the latest process of the supplied instance can be the source.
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
		// A reply to a message is a source only for a send of its own
		// sender that names its change, and its instance is the one
		// Manager derived from that sender and thread.
		instance := src.instanceID(p.Actor, a)
		if ref.sender != "" {
			instance = string(ref.WorkspaceID)
		}
		if p.Status != "succeeded" || p.Revision != r.Revision || p.Project != q.Project ||
			p.From != ref.sender || p.InstanceID == "" || p.InstanceID != instance ||
			p.InstanceID == q.instanceID(target, dst) ||
			p.Handoff == nil || !p.Handoff.Opened || p.Handoff.Source != "" || p.Handoff.ChangeID != ref.ChangeID {
			return nil
		}
		for _, later := range r.Processes[i+1:] {
			if later.InstanceID == p.InstanceID {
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
	if config.TerminalKey != p.TerminalBinding || config.Host && p.Operator == nil {
		return shell.Config{}, false
	}
	if config.Host {
		// The folder and session of the foreground command that started
		// this run, never anything the model or the team chose.
		at := *p.Operator
		config.Operator = &at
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

func (h *Host) stageReview(ctx context.Context, name, id, groups string, q taskRequest, res *TaskResponse) (func(), error) {
	r, err := h.Snapshot()
	p := r.live(name, id)
	if err != nil || p == nil || p.Revision != r.Revision {
		return nil, handoffFailed("changed")
	}
	dst, ready := p.shellBinding(h.home)
	if !ready {
		return nil, handoffFailed("changed")
	}
	// Another project's or checkout's copy answers as an unknown source.
	src, ok := h.reviewSource(r, name, q, dst)
	if !ok {
		return nil, handoffFailed("unknown_change")
	}
	// Finished Processes discard their binding. The change ID includes the
	// binding, base, staged tree and patch, so recapture must match exactly.
	change, err := src.Capture(ctx)
	if err != nil {
		return nil, handoffFailed("copy_failed")
	}
	if change.ID != q.Review.ChangeID {
		return nil, handoffFailed("stale")
	}
	if q.VerifyChanges {
		// A project's gate runs its whole check within the task's one
		// deadline, which ctx carries, and waits for another gate within
		// it: what the gate uses, the reviewer no longer has.
		// Its process group is listed where the run's engine and commands
		// are: the sender's folder of groups for a reply, else the
		// Process's own, which a second Ctrl-C in the Manager that holds
		// the run and recovery after that Manager ended both read.
		if groups == "" {
			groups = h.groupsPath(id)
			_ = os.Mkdir(groups, 0700)
		}
		file := GatePath(h.home, id)
		res.Candidate, res.Checks, res.Gate = dst.Check(ctx, change, q.Checks != "none", file, groups)
		// The gate's file counts within the project's bound on engine and
		// gate files, as an engine's file does.
		if res.Gate != nil && res.Gate.Ran {
			h.pruneOutputFiles(file)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			res.Candidate, res.Checks, res.Gate = "", "", nil
			return nil, errGateStopped
		}
		// A send's reviewer never reads a change its gate failed, nor one
		// whose gate reached the deadline.
		if res.Checks == "checks_failed" && q.Review.sender != "" {
			return nil, errGateFailed
		}
		// A review whose gate reached the task's deadline leaves its
		// reviewer no time: it ends timed out, with what the gate did.
		if ctx.Err() != nil {
			res.Candidate = ""
			return nil, errGateTimeout
		}
	}
	cleanup, err := dst.Stage(ctx, change)
	if err != nil {
		return nil, handoffFailed("copy_failed")
	}
	return cleanup, nil
}

// Do the filesystem work outside the registry lock and inside the process
// lease. Never start the recipient on a fallback copy. A failed export
// preserves the sender's answer and signals an incomplete handoff.
// Satisfies: S1.21.1.
func taskWithHandoff(ctx context.Context, h *Host, name, groups string, q taskRequest, res *TaskResponse, run func() (json.RawMessage, error)) (json.RawMessage, error) {
	if q.branch != nil {
		return q.branch.run(ctx, h, name, res.ProcessID, run)
	}
	if q.Previous != "" {
		r, err := h.Snapshot()
		p := r.live(name, res.ProcessID)
		if err != nil || p == nil || p.Revision != r.Revision {
			return nil, handoffFailed("changed")
		}
		config, ok := p.shellBinding(h.home)
		if !ok {
			return nil, handoffFailed("changed")
		}
		if err := captured(ctx, config, q.Previous); err != nil {
			return nil, err
		}
	}
	if q.Review != nil {
		cleanup, err := h.stageReview(ctx, name, res.ProcessID, groups, q, res)
		if err != nil {
			return nil, err
		}
		defer cleanup()
	}
	result, err := run()
	if err != nil || !q.CaptureChanges && q.Review == nil {
		return result, err
	}
	if ctx.Err() != nil {
		return nil, handoffFailed("interrupted")
	}
	r, err := h.Snapshot()
	p := r.live(name, res.ProcessID)
	if err != nil || p == nil || p.Revision != r.Revision || p.Handoff == nil {
		return nil, handoffFailed("changed")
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
// same instance, project and Actor. A task's end clears its handoff binding,
// so the instance ID links them. Git proves which one, if any, a copy holds.
func (r Registry) merged(p Process) []string {
	if p.InstanceID == "" {
		return nil
	}
	var candidates []string
	for _, review := range slices.Backward(r.Processes) {
		if review.Handoff == nil || review.Handoff.Source == "" || !r.recorded(review.Handoff.Candidate) {
			continue
		}
		i := slices.IndexFunc(r.Processes, func(source Process) bool { return source.ID == review.Handoff.Source })
		if i >= 0 && r.Processes[i].InstanceID == p.InstanceID && r.Processes[i].Project == p.Project && r.Processes[i].Actor == p.Actor {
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
