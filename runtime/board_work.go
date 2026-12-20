package runtime

import (
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"manager/internal/board"
)

func currentIntent(s *board.State, id string, revision int) bool {
	return slices.ContainsFunc(s.Goals, func(g board.Goal) bool { return g.GoalID == id && g.GoalRevision == revision && g.State == "open" })
}

// Check the selected work once more between debit and provider dispatch.
// A late answer from an already dispatched turn keeps the original revision.
func (a *Harness) currentTurn(t *BoardTurn) bool {
	if t.GoalID == "" {
		return true
	}
	m := a.client.m
	return m.host.locked(func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p == nil || p.runningWake() == nil || *p.runningWake() != t.Wake || !p.wakeAllowed(&t.Wake, time.Now()) {
			return unavailable
		}
		s, err := board.Read(filepath.Join(m.host.home, p.mailbox().board))
		if err != nil || !currentIntent(s, t.GoalID, t.GoalRevision) || !slices.ContainsFunc(s.Needs, func(n board.Mark) bool {
			return n.Kind == "need" && n.NeedID == t.NeedID && n.GoalID == t.GoalID && n.GoalRevision == t.GoalRevision
		}) {
			return unavailable
		}
		return nil
	}) == nil
}

// Include the intent actually requested, never the full Goal (other records,
// evidence, and later revisions are outside this particular conversation).
func selectedThread(view board.View, actor string, w Wake) any {
	thread := struct {
		board.View
		Selection string `json:"selection"`
	}{board.View{OwnScope: view.OwnScope}, "Selected thread only; other Board records omitted"}
	for _, n := range view.Needs {
		if n.NeedID == w.NeedID && n.GoalID == w.GoalID && n.GoalRevision == w.GoalRevision && (n.Actor == w.From || n.Actor == actor) {
			thread.Needs = append(thread.Needs, n)
		}
	}
	if len(thread.Needs) == 0 || w.GoalID == "" {
		return thread
	}
	for _, g := range view.Goals {
		if g.GoalID != w.GoalID {
			continue
		}
		if g.GoalRevision == w.GoalRevision {
			thread.Goals = []board.Goal{{Mark: g.Mark, State: g.State}}
		} else {
			for _, m := range g.Prior {
				if m.GoalRevision == w.GoalRevision {
					thread.Goals = []board.Goal{{Mark: m, State: "superseded"}}
					break
				}
			}
		}
		break
	}
	return thread
}

// WorkReview freezes one operator edit. The reviewed reader cannot post as an
// Actor, issue a grant or choose the identity of a different sender.
type WorkReview struct {
	box                            *Inbox
	address                        InboxAddress
	id, kind, to, text, submission string
	revision                       int
	target                         workTarget
	until                          time.Time
}

type workTarget struct{ process, status string }

func (q *WorkReview) recipient(r *Registry, box mailbox) (workTarget, error) {
	if q.kind != "ask" {
		if q.to != "" || q.kind != "revise" && q.kind != "note" {
			return workTarget{}, noBoard
		}
		return workTarget{status: "shared · no run"}, nil
	}
	if r.Actors[q.to].Agent.Driver != "harness" || q.box.networks == "" || boardNetworks(r.AccessFor(q.to)) != q.box.networks {
		return workTarget{}, errors.New("select a harness Actor on this Board")
	}
	p := r.Live(q.to)
	if p == nil {
		s, err := q.box.host.activeStandby(r, q.to)
		if err != nil {
			return workTarget{}, err
		}
		if s != nil && s.From == standbyUser && s.GoalID == q.id && s.GoalRevision == q.revision && s.Project == q.address.Project && s.Workspace == string(q.address.WorkspaceID) {
			return workTarget{process: s.ID, status: "offline · standby may spend one Board turn until " + s.Until.Format(time.RFC3339)}, nil
		}
		return workTarget{status: "offline · queued only; no matching standby"}, nil
	}
	if p.Revision != r.Revision || !same(p.Access, r.AccessFor(q.to)) || p.mailbox().board != box.board || p.Status != "running" {
		return workTarget{}, errors.New("recipient on another Board or registration")
	}
	target := workTarget{process: p.ID, status: "online · no operator grant"}
	if g := p.Listening; g != nil && !g.Shell && slices.Contains(g.From, "@user") && g.Remaining > 0 && time.Now().Before(g.Until) {
		target.status = fmt.Sprintf("may spend one Board turn · %d left until %s", g.Remaining, g.Until.UTC().Format(time.RFC3339Nano))
	}
	return target, nil
}

func (q *WorkReview) Effect() string { return q.target.status }

func (b *Inbox) ReviewWork(address InboxAddress, id string, revision int, kind, to, text string) (*WorkReview, error) {
	q := &WorkReview{box: b, address: address, id: id, revision: revision, kind: kind, to: to, text: text, submission: rand.Text(), until: time.Now().Add(5 * time.Minute)}
	err := b.locked(address, func(r *Registry, box mailbox) error {
		if box.board == "" {
			return noBoard
		}
		var err error
		q.target, err = q.recipient(r, box)
		if err != nil {
			return err
		}
		s, err := board.Read(filepath.Join(b.host.home, box.board))
		if err != nil {
			return noBoard
		}
		s.Reconcile(r.boardStatus)
		// Validate on a disposable snapshot; no durable writes during preview.
		_, err = q.apply(s)
		return err
	})
	if err != nil {
		return nil, err
	}
	return q, nil
}

func (q *WorkReview) apply(s *board.State) (board.Mark, error) {
	if q.kind == "revise" {
		return s.ReviseGoal(q.id, q.revision, q.text)
	}
	return s.SubmitWork(q.id, q.revision, q.kind, q.to, q.text, q.submission, q.box.revision)
}

func (q *WorkReview) Confirm() (board.Mark, error) {
	var result board.Mark
	b := q.box
	err := b.locked(q.address, func(r *Registry, box mailbox) error {
		target, err := q.recipient(r, box)
		if err != nil || target != q.target || !time.Now().Before(q.until) {
			return errors.New("recipient or review changed · draft kept")
		}
		state, err := b.host.loadBoard(r, box.board)
		if err != nil {
			return err
		}
		result, err = q.apply(state)
		if err != nil {
			return err
		}
		if err = state.CheckSize(); err != nil {
			return err
		}
		if b.host.saveJSON(box.board, state) != nil {
			return noBoard
		}
		return nil
	})
	return result, err
}

// A workbench exchange must be pinned to the same Board as this lease.
func (a *Harness) ReviewWorkExchange(b *Inbox, address InboxAddress, id string, revision int, name string) (*PairReview, error) {
	m := a.client.m
	if id == "" || b == nil || b.host.home != m.host.home || b.name != m.name {
		return nil, noBoard
	}
	q, err := a.ReviewExchange(name)
	if err != nil {
		return nil, err
	}
	q.goal, q.revision = id, revision
	err = b.locked(address, func(r *Registry, box mailbox) error {
		p, _, err := q.check(r)
		if err != nil {
			return err
		}
		if p.mailbox().board != box.board {
			return noBoard
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return q, nil
}

// A fresh private card must never acquire a link through text equality.
// A duplicate proposal can be linked explicitly by ID instead.
func (b *Inbox) PublishWork(addr InboxAddress, scope, text string) (board.Mark, error) {
	return b.operatorMark(addr, func(s *board.State) (board.Mark, error) {
		n := len(s.Goals)
		m, err := s.OperatorGoal("goal", scope, board.Proposal{Text: text})
		if err == nil && n == len(s.Goals) {
			return board.Mark{}, fmt.Errorf("already proposed · L to link #%s", m.GoalID)
		}
		return m, err
	})
}
