// Durable per-goal work conversation between the operator and Actors.
package board

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

const (
	// maxJournal bounds each goal's history. New publications fail when it is
	// full; resolutions of journaled questions always have a reserved slot.
	maxJournal = 32
	// maxBoardJSON leaves a generous margin under Read's 2 MiB limit for
	// non-discretionary writes (exits, resolutions, rolling replay).
	maxBoardJSON = 3 << 19 // 1.5 MiB
)

// validSubmission accepts the 26-character base32 form of crypto/rand.Text.
func validSubmission(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, r := range id {
		if (r < 'A' || r > 'Z') && (r < '2' || r > '7') {
			return false
		}
	}
	return true
}

// SubmitWork records one operator confirmation on an open goal at the
// expected revision. kind "note" is a shared @user decision (to must be
// empty); kind "ask" opens a need addressed to the named Actor. The board
// does not check that the Actor exists, grants nothing and never writes as
// that Actor. A repeated submission with identical fields returns the
// original Mark, even after resolution; reuse with other fields is rejected.
// Operator only: absent from the model tool schema.
func (s *State) SubmitWork(goal string, expected int, kind, to, text, submission string, registration uint64) (Mark, error) {
	want := map[string]string{"note": "note", "ask": "need"}[kind]
	if want == "" || !validSubmission(submission) || registration == 0 || !validText(text) ||
		(kind == "note") != (to == "") || to != "" && (to == operator || !validText(to)) {
		return Mark{}, errors.New("invalid_mark")
	}
	if prev, ok := s.submitted(submission); ok {
		if prev.GoalID != goal || prev.GoalRevision != expected || prev.Kind != want || prev.To != to || prev.Text != text || prev.Registration != registration {
			return Mark{}, errors.New("submission_conflict")
		}
		return prev, nil
	}
	g := s.goal(goal)
	if g == nil {
		return Mark{}, errors.New("goal_not_found")
	}
	if expected != g.GoalRevision {
		return Mark{}, errors.New("stale_revision")
	}
	if g.State != "open" {
		return Mark{}, errors.New("goal_not_open")
	}
	m := Mark{
		Kind: want, To: to, Actor: operator, Scope: g.Scope, GoalID: goal, GoalRevision: expected,
		Text: text, Submission: submission, Registration: registration, At: time.Now().UTC(),
	}
	room := 1
	if want == "need" {
		count := 0
		for _, n := range s.Needs {
			if n.Kind == "need" {
				count++
			}
		}
		if count >= maxNeeds {
			return Mark{}, errors.New("needs_full")
		}
		room = 2 // reserve the resolution
	}
	if !g.journalRoom(room) {
		return Mark{}, errors.New("journal_full")
	}
	if want == "need" {
		m.NeedID = rand.Text()[:12]
		s.Needs = append(s.Needs, m)
	}
	g.archive(m)
	s.record(m)
	return m, nil
}

// submitted finds an accepted submission. Journals never evict, so this
// holds for as long as the goal exists.
func (s *State) submitted(id string) (Mark, bool) {
	for _, g := range s.Goals {
		for _, j := range g.Journal {
			if j.Submission == id {
				return j, true
			}
		}
	}
	return Mark{}, false
}

// openThreads counts journaled questions that still need a resolution slot.
func (g *Goal) openThreads() int {
	open := 0
	for _, j := range g.Journal {
		switch j.Kind {
		case "need":
			open++
		case "resolved":
			open--
		}
	}
	return open
}

func (g *Goal) journalRoom(n int) bool {
	return len(g.Journal)+n+g.openThreads() <= maxJournal
}

func (g *Goal) journaled(need string) bool {
	return slices.ContainsFunc(g.Journal, func(j Mark) bool { return j.Kind == "need" && j.NeedID == need })
}

// archive never writes through a snapshot that shares the old array.
func (g *Goal) archive(m Mark) {
	g.Journal = append(slices.Clip(g.Journal), m)
}

// validJournal checks one goal's persisted conversation, including that
// every answer and resolution follows its question.
func validJournal(g *Goal) bool {
	if len(g.Journal) > maxJournal || g.Unarchived < 0 {
		return false
	}
	threads := map[string]int{} // 1 open, 2 resolved
	for _, j := range g.Journal {
		if j.GoalID != g.GoalID || j.GoalRevision < 1 || j.GoalRevision > g.GoalRevision || j.Scope != g.Scope || j.Actor == "" ||
			j.Submission != "" && (!validSubmission(j.Submission) || j.Actor != operator || j.Registration == 0) {
			return false
		}
		text := validText(j.Text)
		switch j.Kind {
		case "note":
			text = text && j.Submission != "" && j.To == "" && j.NeedID == ""
		case "finding":
			text = text && j.Submission == "" && j.NeedID == ""
		case "trail": // an exit trail carries the runtime's state, never refuse it
			text = j.Submission == "" && j.NeedID == ""
		case "need":
			text = text && j.NeedID != "" && threads[j.NeedID] == 0
			threads[j.NeedID] = 1
		case "answer":
			text = text && j.Submission == "" && threads[j.NeedID] == 1
		case "resolved":
			// A resolution keeps whatever the resolver's claim carried.
			text = j.Submission == "" && threads[j.NeedID] == 1
			threads[j.NeedID] = 2
		default:
			return false
		}
		if !text {
			return false
		}
	}
	return len(g.Journal)+g.openThreads() <= maxJournal
}

// validThreads ties open journaled questions to open needs and keeps
// submission IDs unique across the board.
func (s *State) validThreads() bool {
	seen := map[string]bool{}
	for _, g := range s.Goals {
		for _, j := range g.Journal {
			if j.Submission != "" {
				if seen[j.Submission] {
					return false
				}
				seen[j.Submission] = true
			}
			if j.Kind == "need" && !slices.ContainsFunc(g.Journal, func(r Mark) bool { return r.Kind == "resolved" && r.NeedID == j.NeedID }) &&
				!slices.ContainsFunc(s.Needs, func(n Mark) bool { return n.Kind == "need" && n.NeedID == j.NeedID && n.GoalID == g.GoalID }) {
				return false
			}
		}
	}
	for _, n := range s.Needs {
		if n.Submission == "" {
			continue
		}
		g := s.goal(n.GoalID)
		if n.Kind != "need" || g == nil || !slices.ContainsFunc(g.Journal, func(j Mark) bool {
			return j.Kind == "need" && j.NeedID == n.NeedID && j.Submission == n.Submission && j.Registration == n.Registration
		}) {
			return false
		}
	}
	return true
}

// Copy returns a deep copy that shares no slice or pointer storage.
func (s *State) Copy() *State {
	c := *s
	c.Goals = slices.Clone(s.Goals)
	for i := range c.Goals {
		g := &c.Goals[i]
		if g.Holder != nil {
			h := *g.Holder
			g.Holder = &h
		}
		g.Evidence, g.Prior, g.Journal = slices.Clone(g.Evidence), slices.Clone(g.Prior), slices.Clone(g.Journal)
	}
	c.Claims, c.Reservations, c.Notes = slices.Clone(s.Claims), slices.Clone(s.Reservations), slices.Clone(s.Notes)
	c.Needs, c.Changes = slices.Clone(s.Needs), slices.Clone(s.Changes)
	return &c
}

// CheckSize reports board_full when the encoded board exceeds the reserve
// under Read's limit. Call it after a discretionary write, before saving.
func (s *State) CheckSize() error {
	data, err := json.Marshal(s)
	if err != nil || len(data) > maxBoardJSON {
		return errors.New("board_full")
	}
	return nil
}
