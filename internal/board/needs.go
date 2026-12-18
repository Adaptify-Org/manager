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

// Answer links an independent contribution to one open question.
type Answer struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func (in Input) isNeed() bool { return in.Need != nil || in.Answer != nil || in.Resolve != nil }

// Operator accepts only need operations. A board address selects access,
// never the author. Only opening a need takes a scope.
// Satisfies: S1.7.4.
func (s *State) Operator(scope string, in Input) (Mark, error) {
	if in.Need == nil && scope != "" {
		return Mark{}, errors.New("invalid_scope")
	}
	return s.changeNeed(Mark{Actor: operator, Scope: scope}, in)
}

// Keep the full conversation until explicitly resolved. Replies follow the
// question's scope so a watcher can see help from a different work area.
func (s *State) changeNeed(m Mark, in Input) (Mark, error) {
	m.GoalID = ""
	m.At = time.Now().UTC()
	var id string
	switch {
	case in.Need != nil && in == (Input{Need: in.Need}) && validText(*in.Need):
		if !ValidScope(m.Scope) {
			return Mark{}, errors.New("invalid_scope")
		}
		count := 0
		for _, n := range s.Needs {
			if n.Kind != "need" {
				continue
			}
			count++
			if n.Actor == m.Actor && n.RunnerID == m.RunnerID && n.Scope == m.Scope && n.Text == *in.Need {
				return n, nil
			}
		}
		if count >= maxNeeds {
			return Mark{}, errors.New("needs_full")
		}
		m.Kind, m.NeedID, m.Text = "need", rand.Text()[:12], *in.Need
		s.Needs = append(s.Needs, m)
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
	question := s.Needs[i]
	m.Scope, m.NeedID = question.Scope, id
	if in.Answer != nil {
		count := 0
		for _, a := range s.Needs {
			if a.Kind != "answer" || a.NeedID != id {
				continue
			}
			if a.Actor == m.Actor && a.RunnerID == m.RunnerID && a.Text == in.Answer.Text {
				return a, nil
			}
			count++
		}
		if count >= maxAnswers || (count == maxAnswers-1 && m.Actor != operator) {
			return Mark{}, errors.New("answers_full")
		}
		m.Kind, m.Text = "answer", in.Answer.Text
		s.Needs = append(s.Needs, m)
	} else {
		if m.Actor != operator && (m.Actor != question.Actor || m.RunnerID != question.RunnerID) {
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
	}
	s.record(m)
	return m, nil
}
