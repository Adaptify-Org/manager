package runtime

import (
	"errors"
	"slices"

	"manager/internal/board"
)

// WorkQuestion is an operator-only projection. Neither a provider transcript
// nor permissions, process details or usage enter the shared Board.
type WorkQuestion struct {
	Request               board.Mark
	Replies               []board.Mark
	ReplyTurn, ReturnTurn string
}

func (q WorkQuestion) Busy() bool {
	return q.ReplyTurn == "running" || q.ReturnTurn == "running"
}

// Only include receipts from the same registration, Board and workspace.
// A Process drops its workspace scope on exit, but the runner ID remains.
func (b *Inbox) questions(r *Registry, address InboxAddress, needs []board.Mark) []WorkQuestion {
	var result []WorkQuestion
	for _, n := range needs {
		if n.Kind == "need" && n.GoalID != "" {
			result = append(result, WorkQuestion{Request: n})
		}
	}
	if len(result) == 0 {
		return nil
	}
	for i := range result {
		q := &result[i]
		for _, m := range needs {
			if m.Kind == "answer" && m.NeedID == q.Request.NeedID && m.GoalID == q.Request.GoalID && m.GoalRevision == q.Request.GoalRevision {
				q.Replies = append(q.Replies, m)
			}
		}
	}
	binding := taskRequest{Project: address.Project, WorkspaceID: address.WorkspaceID}
	for i := range r.Processes {
		p := &r.Processes[i]
		if len(p.Wakes) == 0 || p.Revision != r.Revision || p.Project != address.Project || p.Definition.Agent.Driver != "harness" || p.InstanceID == "" || p.InstanceID != binding.instanceID(p.Actor, p.Definition) || boardNetworks(p.Access) != b.networks {
			continue
		}
		for _, w := range p.Wakes {
			for i := range result {
				q := &result[i]
				n := q.Request
				if n.NeedID != w.NeedID || n.GoalID != w.GoalID || n.GoalRevision != w.GoalRevision {
					continue
				}
				switch {
				case w.Kind == "need" && n.To == p.Actor && n.Actor == w.From:
					q.ReplyTurn = w.State
				case w.Kind == "answer" && n.Actor == p.Actor && n.To == w.From:
					q.ReturnTurn = w.State
				}
			}
		}
	}
	return result
}

// WorkSnapshot collects open questions and their attempts at the same instant
// as the work journal. It does not create inbox subscriptions or admit work.
func (b *Inbox) WorkSnapshot(address InboxAddress) (board.View, []WorkQuestion, error) {
	var questions []WorkQuestion
	view, err := b.boardSnapshot(address, &questions)
	return view, questions, err
}

// ResolveQuestion is a local operator action. Never close a different thread,
// discard a reply that arrived during review, or race a participant still using
// the question. A superseded thread can be closed from the newer goal view.
func (b *Inbox) ResolveQuestion(address InboxAddress, goal board.Mark, reviewed WorkQuestion) error {
	changed := errors.New("question changed · refresh and review again")
	if goal.GoalID == "" || reviewed.Request.GoalID != goal.GoalID {
		return changed
	}
	return b.locked(address, func(r *Registry, box mailbox) error {
		s, err := b.host.loadBoard(r, box.board)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(s.Goals, func(g board.Goal) bool { return g.Mark == goal }) {
			return changed
		}
		for _, q := range b.questions(r, address, s.Needs) {
			if q.Request != reviewed.Request {
				continue
			}
			if q.Busy() {
				return errors.New("turn in progress · wait and refresh")
			}
			if !slices.Equal(q.Replies, reviewed.Replies) || q.ReplyTurn != reviewed.ReplyTurn || q.ReturnTurn != reviewed.ReturnTurn {
				return changed
			}
			if _, err = s.Operator("", board.Input{Resolve: &q.Request.NeedID}); err != nil {
				return err
			}
			if b.host.saveJSON(box.board, s) != nil {
				return noBoard
			}
			return nil
		}
		return changed
	})
}
