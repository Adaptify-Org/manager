// Open questions and replies outlive the requesting Process, not the board.
// Satisfies: S1.7.4.
package board

import (
	"crypto/rand"
	"errors"
	"slices"
	"time"
)

const (
	maxNeeds   = 8
	maxAnswers = 5       // Last slot is reserved for an operator reply.
	operator   = "@user" // not a legal Actor name
)

// Invitation is a public question for a specific Actor, not a grant. Only
// the harness runtime can validate the destination against the registry.
type Invitation struct {
	Actor string `json:"actor"`
	Text  string `json:"text"`
}

// Answer links an independent contribution to one open question.
type Answer struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func (in Input) isNeed() bool {
	return in.Invite != nil || in.Need != nil || in.Answer != nil || in.Resolve != nil
}

// Operator accepts only need operations. A board address selects access,
// never the author. Only opening a need takes a scope.
// Satisfies: S1.7.4.
func (s *State) Operator(scope string, in Input) (Mark, error) {
	if in.Invite != nil || in.Need == nil && scope != "" {
		return Mark{}, errors.New("invalid_scope")
	}
	return s.changeNeed(Mark{Actor: operator, Scope: scope}, in)
}

// Keep the full conversation until explicitly resolved. Replies follow the
// question's scope so a watcher can see help from a different work area.
func (s *State) changeNeed(m Mark, in Input) (Mark, error) {
	if i := in.Invite; i != nil && in == (Input{Invite: i}) && i.Actor != m.Actor && validText(i.Actor) {
		m.To = i.Actor
		in = Input{Need: &i.Text}
	}
	goalID, revision := m.GoalID, m.GoalRevision
	m.GoalID, m.GoalRevision = "", 0
	m.At = time.Now().UTC()
	var id string
	switch {
	case in.Need != nil && in == (Input{Need: in.Need}) && validText(*in.Need):
		if !ValidScope(m.Scope) {
			return Mark{}, errors.New("invalid_scope")
		}
		// A question under a taken goal belongs to the revision the claim
		// works on. The goal's scope never widens the claim's grant.
		if g := s.goal(goalID); g != nil {
			if !covers(m.Scope, g.Scope) {
				return Mark{}, errors.New("invalid_scope")
			}
			m.Scope, m.GoalID, m.GoalRevision = g.Scope, goalID, revision
		}
		count := 0
		for _, n := range s.Needs {
			if n.Kind != "need" {
				continue
			}
			count++
			// Operator submissions are identified by ID, never merged by text.
			if n.Submission == "" && n.To == m.To && n.Actor == m.Actor && n.InstanceID == m.InstanceID && n.Scope == m.Scope && n.Text == *in.Need && n.GoalID == m.GoalID && n.GoalRevision == m.GoalRevision {
				return n, nil
			}
		}
		if count >= maxNeeds {
			return Mark{}, errors.New("needs_full")
		}
		// A goal-linked question also reserves a journal slot for its resolution.
		g := s.goal(m.GoalID)
		if g != nil && !g.journalRoom(2) {
			return Mark{}, errors.New("journal_full")
		}
		m.Kind, m.NeedID, m.Text = "need", rand.Text()[:12], *in.Need
		s.Needs = append(s.Needs, m)
		if g != nil {
			g.archive(m)
		}
		s.record(m)
		return m, nil
	case in.Answer != nil && in == (Input{Answer: in.Answer}) && validText(in.Answer.Text):
		id = in.Answer.ID
	case in.Resolve != nil && in == (Input{Resolve: in.Resolve}):
		id = *in.Resolve
	default:
		return Mark{}, errors.New("invalid_mark")
	}
	i := slices.IndexFunc(s.Needs, func(n Mark) bool { return n.Kind == "need" && n.NeedID == id })
	if i < 0 {
		return Mark{}, errors.New("need_not_found")
	}
	// Replies and resolutions belong to the question, whatever the responder holds.
	question := s.Needs[i]
	m.Scope, m.NeedID, m.GoalID, m.GoalRevision = question.Scope, id, question.GoalID, question.GoalRevision
	// Threads opened before journals existed are not linked retroactively.
	g := s.goal(question.GoalID)
	if g != nil && !g.journaled(id) {
		g = nil
	}
	if in.Answer != nil {
		count := 0
		for _, a := range s.Needs {
			if a.Kind != "answer" || a.NeedID != id {
				continue
			}
			if a.Actor == m.Actor && a.InstanceID == m.InstanceID && a.Text == in.Answer.Text {
				return a, nil
			}
			count++
		}
		if count >= maxAnswers || (count == maxAnswers-1 && m.Actor != operator) {
			return Mark{}, errors.New("answers_full")
		}
		if g != nil && !g.journalRoom(1) {
			return Mark{}, errors.New("journal_full")
		}
		m.Kind, m.Text = "answer", in.Answer.Text
		s.Needs = append(s.Needs, m)
		if g != nil {
			g.archive(m)
		}
	} else {
		if m.Actor != operator && (m.Actor != question.Actor || m.InstanceID != question.InstanceID) {
			return Mark{}, errors.New("not_requester")
		}
		// Archive into ordinary rolling notes without replaying old events.
		for _, item := range s.Needs {
			if item.NeedID == id {
				s.remember(item)
			}
		}
		s.Needs = slices.DeleteFunc(s.Needs, func(n Mark) bool { return n.NeedID == id })
		m.Kind = "resolved"
		if g != nil {
			g.archive(m) // always fits: its slot was reserved by the question
		}
	}
	s.record(m)
	return m, nil
}
