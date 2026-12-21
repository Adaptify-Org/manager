// Goals belong to the workspace. A live Process can take one, but neither
// a successful exit nor a failed attempt decides whether the goal is done.
package board

import (
	"crypto/rand"
	"errors"
	"slices"
	"time"
)

const (
	maxGoals    = 32
	maxEvidence = 4
	maxPrior    = 8 // revisions beyond this are rejected, never evicted
)

// The current holder is the live claim with the matching goal_id. Do not
// duplicate a lease in the durable record or depend on a worker to clean up.
// Prior keeps every superseded intent, oldest first, with its own author.
type Goal struct {
	Mark
	State    string `json:"state"`
	Holder   *Mark  `json:"holder,omitempty"` // computed before scope filtering
	Evidence []Mark `json:"evidence,omitempty"`
	Prior    []Mark `json:"prior,omitempty"`
	// Journal is the immutable, non-evicting conversation of this goal.
	// Unarchived counts crash/exit trails kept only in rolling evidence
	// because the journal was full.
	Journal    []Mark `json:"journal,omitempty"`
	Unarchived int    `json:"unarchived,omitempty"`
}

type Proposal struct {
	Text   string `json:"text"`
	Parent string `json:"parent,omitempty"`
}

func (s *State) goal(id string) *Goal {
	for i := range s.Goals {
		if s.Goals[i].GoalID == id {
			return &s.Goals[i]
		}
	}
	return nil
}

// validPrior checks that history is a dense chain of the same goal. A
// revision changes only intent, so scope and parent never vary.
func validPrior(g Goal) bool {
	if len(g.Prior) > maxPrior {
		return false
	}
	for i, p := range g.Prior {
		if p.Kind != "goal" || p.GoalID != g.GoalID || p.GoalRevision != i+1 || p.Scope != g.Scope || p.Parent != g.Parent || p.Actor == "" || !validText(p.Text) {
			return false
		}
	}
	return true
}

func (s *State) propose(m Mark, p Proposal) (Mark, error) {
	if !ValidScope(m.Scope) {
		return Mark{}, errors.New("invalid_scope")
	}
	if !validText(p.Text) {
		return Mark{}, errors.New("invalid_mark")
	}
	if p.Parent != "" && s.goal(p.Parent) == nil {
		return Mark{}, errors.New("goal_not_found")
	}
	for _, g := range s.Goals {
		if g.State != "done" && g.Actor == m.Actor && g.InstanceID == m.InstanceID && g.Scope == m.Scope && g.Text == p.Text && g.Parent == p.Parent {
			return g.Mark, nil
		}
	}
	if len(s.Goals) >= maxGoals {
		return Mark{}, errors.New("goals_full")
	}
	// A held goal's revision belongs to that goal, not to the proposal.
	m.Kind, m.Text, m.Parent, m.GoalID, m.GoalRevision, m.At = "goal", p.Text, p.Parent, rand.Text()[:12], 1, time.Now().UTC()
	s.Goals = append(s.Goals, Goal{Mark: m, State: "open"})
	s.record(m)
	return m, nil
}

// ReviseGoal replaces the intent of an open, unheld goal when expected is
// still its current revision. The superseded intent stays in Prior with its
// author. Records made under an earlier revision keep their tag. Operator
// only: this is deliberately absent from the model tool schema.
func (s *State) ReviseGoal(id string, expected int, text string) (Mark, error) {
	g := s.goal(id)
	if g == nil {
		return Mark{}, errors.New("goal_not_found")
	}
	if !validText(text) {
		return Mark{}, errors.New("invalid_mark")
	}
	if expected != g.GoalRevision {
		return Mark{}, errors.New("stale_revision")
	}
	if text == g.Text {
		return g.Mark, nil
	}
	if g.State != "open" {
		return Mark{}, errors.New("goal_not_open")
	}
	if slices.ContainsFunc(s.Claims, func(c Mark) bool { return c.GoalID == id }) {
		return Mark{}, errors.New("goal_busy")
	}
	if len(g.Prior) >= maxPrior {
		return Mark{}, errors.New("revisions_full")
	}
	for _, x := range s.Goals {
		if x.GoalID != id && x.State != "done" && x.Actor == operator && x.InstanceID == "" && x.Scope == g.Scope && x.Text == text && x.Parent == g.Parent {
			return Mark{}, errors.New("goal_conflict")
		}
	}
	g.Prior = append(slices.Clip(g.Prior), g.Mark)
	g.Mark = Mark{
		Kind: "goal", Actor: operator, Scope: g.Scope, Parent: g.Parent, GoalID: id,
		GoalRevision: g.GoalRevision + 1, Text: text, At: time.Now().UTC(),
	}
	m := g.Mark
	m.Kind = "revise"
	s.record(m)
	return g.Mark, nil
}

// Only the local operator can decide priorities or remove a finished leaf.
// These operations are deliberately absent from the model tool schema.
func (s *State) OperatorGoal(action, target string, p Proposal) (Mark, error) {
	if action == "goal" {
		return s.propose(Mark{Actor: operator, Scope: target}, p)
	}
	if p != (Proposal{}) {
		return Mark{}, errors.New("invalid_mark")
	}
	g := s.goal(target)
	if g == nil {
		return Mark{}, errors.New("goal_not_found")
	}
	for _, m := range s.Claims {
		if m.GoalID == target {
			return Mark{}, errors.New("goal_busy")
		}
	}
	m := Mark{Kind: action, Actor: operator, Scope: g.Scope, GoalID: target, GoalRevision: g.GoalRevision, At: time.Now().UTC()}
	switch action {
	case "park":
		g.State = "parked"
	case "reopen":
		g.State = "open"
	case "done":
		g.State = "done"
	case "forget":
		// Open questions keep their goal for history until resolved.
		if g.State != "done" || slices.ContainsFunc(s.Goals, func(child Goal) bool { return child.Parent == target }) ||
			slices.ContainsFunc(s.Needs, func(n Mark) bool { return n.GoalID == target }) {
			return Mark{}, errors.New("goal_in_use")
		}
		s.Goals = slices.DeleteFunc(s.Goals, func(x Goal) bool { return x.GoalID == target })
	default:
		return Mark{}, errors.New("invalid_mark")
	}
	s.record(m)
	return m, nil
}

func (in Input) isGoal() bool { return in.Goal != nil || in.Take != nil || in.Drop != nil }

// The registry lock serializes competing takes. Only an Actor whose existing
// scope covers the goal can adopt it. A goal never expands an Actor's grant.
func (s *State) changeGoal(process string, in Input) (Mark, error) {
	claim, ok := s.liveClaim(process)
	if !ok {
		return Mark{}, errors.New("claim_required")
	}
	var id string
	switch {
	case in.Goal != nil && in == (Input{Goal: in.Goal}):
		return s.propose(claim, *in.Goal)
	case in.Take != nil && in == (Input{Take: in.Take}):
		id = *in.Take
	case in.Drop != nil && in == (Input{Drop: in.Drop}):
		id = *in.Drop
	default:
		return Mark{}, errors.New("invalid_mark")
	}
	g := s.goal(id)
	if g == nil {
		return Mark{}, errors.New("goal_not_found")
	}
	if !covers(claim.Scope, g.Scope) {
		return Mark{}, errors.New("invalid_scope")
	}
	if in.Drop != nil {
		if claim.GoalID != id {
			return Mark{}, errors.New("not_holder")
		}
		return s.dropGoal(process, time.Now().UTC()), nil
	}
	if g.State != "open" {
		return Mark{}, errors.New("goal_not_open")
	}
	if claim.GoalID != "" && claim.GoalID != id {
		return Mark{}, errors.New("goal_limit")
	}
	for _, m := range s.Claims {
		if m.GoalID == id && m.ProcessID != process {
			return Mark{}, errors.New("goal_busy")
		}
	}
	// A held goal cannot be revised, so a retried take sees the same revision.
	m := claim
	m.Kind, m.Scope, m.GoalID, m.GoalRevision, m.At = "take", g.Scope, id, g.GoalRevision, time.Now().UTC()
	if claim.GoalID == "" {
		for i := range s.Claims {
			if s.Claims[i].ProcessID == process {
				s.Claims[i].GoalID, s.Claims[i].GoalRevision = id, g.GoalRevision
			}
		}
		s.record(m)
	}
	return m, nil
}

// The drop keeps the revision the claim worked under.
func (s *State) dropGoal(process string, at time.Time) Mark {
	for i, m := range s.Claims {
		if m.ProcessID == process && m.GoalID != "" {
			s.Claims[i].GoalID, s.Claims[i].GoalRevision = "", 0
			if g := s.goal(m.GoalID); g != nil {
				m.Scope = g.Scope
			}
			m.Kind, m.At = "drop", at
			s.record(m)
			return m
		}
	}
	return Mark{}
}

// Evidence is tagged with the claim's revision, never the goal's latest.
func (s *State) evidence(m Mark) Mark {
	if g := s.goal(m.GoalID); g != nil {
		m.Scope = g.Scope
		g.Evidence = append(g.Evidence, m)
		g.Evidence = g.Evidence[max(0, len(g.Evidence)-maxEvidence):]
		// Publish pre-checks room; a reconciled exit is never refused.
		if g.journalRoom(1) {
			g.archive(m)
		} else {
			g.Unarchived++
		}
	}
	s.record(m)
	return m
}
