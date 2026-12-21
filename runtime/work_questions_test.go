package runtime

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"manager/internal/board"
)

func TestWorkQuestionLifecycle(t *testing.T) {
	x := newPairRig(t)
	r := x.state()
	box := x.host.OpenInbox(&r, "steward")
	g, err := box.PublishWork(x.addr, ".", "Keep work running")
	pairCheck(t, err)
	ask := func() board.Mark {
		q, err := box.ReviewWork(x.addr, g.GoalID, g.GoalRevision, "ask", "edda", "Which assertion failed?")
		pairCheck(t, err)
		n, err := q.Confirm()
		pairCheck(t, err)
		return n
	}
	n := ask()
	other := ask()
	if n.NeedID == other.NeedID {
		t.Fatal("distinct submissions merged")
	}
	read := func() WorkQuestion {
		t.Helper()
		_, qs, err := box.WorkSnapshot(x.addr)
		pairCheck(t, err)
		if len(qs) != 2 || qs[0].Request != n || qs[1].Request != other || qs[1].ReplyTurn != "" {
			t.Fatal("wrong thread", qs)
		}
		return qs[0]
	}
	if q := read(); q.ReplyTurn != "" || x.state().Live("edda") != nil {
		t.Fatal("read started work")
	}
	b := x.open("edda", "1111111111111111")
	pairCheck(t, x.host.Listen("edda", b.client.m.id, &Participation{From: []string{"@user"}, Remaining: 1, Until: time.Now().Add(time.Minute)}))
	turn, err := b.AdmitBoardTurn()
	pairCheck(t, err)
	if turn == nil || turn.NeedID != n.NeedID {
		t.Fatal(turn)
	}
	if q := read(); !q.Busy() || box.ResolveQuestion(x.addr, g, q) == nil {
		t.Fatal("closed a running turn", q)
	}
	_, err = b.RunBoardTurn(t.Context(), turn, func(ctx context.Context) (string, error) {
		return b.Call(ctx, "board", fmt.Sprintf(`{"answer":{"id":%q,"text":"No reboot evidence"}}`, n.NeedID))
	})
	pairCheck(t, err)
	b.Close()
	q := read()
	if q.ReplyTurn != "finished" || len(q.Replies) != 1 || q.Replies[0].Actor != "edda" {
		t.Fatal("lost cold history", q)
	}
	_, qs, err := box.WorkSnapshot(InboxAddress{Project: x.addr.Project, WorkspaceID: workspaceID(strings.Repeat("a", 64))})
	pairCheck(t, err)
	if len(qs) != 0 {
		t.Fatal("other workspace inherited activity")
	}
	_, err = box.OperatorNeed(x.addr, "", board.Input{Answer: &board.Answer{ID: n.NeedID, Text: "More evidence"}})
	pairCheck(t, err)
	if box.ResolveQuestion(x.addr, g, q) == nil {
		t.Fatal("stale review discarded an answer")
	}
	q = read()
	review, err := box.ReviewWork(x.addr, g.GoalID, 1, "revise", "", "Recover after reboot")
	pairCheck(t, err)
	next, err := review.Confirm()
	pairCheck(t, err)
	if box.ResolveQuestion(x.addr, g, q) == nil {
		t.Fatal("stale intent")
	}
	pairCheck(t, box.ResolveQuestion(x.addr, next, read()))
	view, qs, err := box.WorkSnapshot(x.addr)
	pairCheck(t, err)
	if len(qs) != 1 || qs[0].Request != other || len(view.Goals) != 1 || view.Goals[0].State != "open" {
		t.Fatal("wrong closure", qs)
	}
	history := view.Goals[0].Journal
	if last := history[len(history)-1]; last.Kind != "resolved" || last.GoalRevision != 1 || last.NeedID != n.NeedID {
		t.Fatal("wrong archived revision", last)
	}
}

func TestWorkInterruptedReceipt(t *testing.T) {
	x := newPairRig(t)
	r := x.state()
	box := x.host.OpenInbox(&r, "steward")
	g, err := box.PublishWork(x.addr, ".", "Test disconnect")
	pairCheck(t, err)
	waiter, err := x.host.Standby("edda", r.Revision, x.addr, g.GoalID, 1, "@user", time.Now().Add(time.Minute))
	pairCheck(t, err)
	defer waiter.Close()
	review, err := box.ReviewWork(x.addr, g.GoalID, 1, "ask", "edda", "Check logs")
	pairCheck(t, err)
	if !strings.Contains(review.Effect(), "standby") {
		t.Fatal(review.Effect())
	}
	n, err := review.Confirm()
	pairCheck(t, err)
	b, turn, err := waiter.Activate(t.Context(), "2222222222222222")
	pairCheck(t, err)
	if turn.NeedID != n.NeedID || turn.Shell {
		t.Fatal(turn)
	}
	b.Close() // consumed, no successful completion
	_, qs, err := box.WorkSnapshot(x.addr)
	pairCheck(t, err)
	if len(qs) != 1 || qs[0].ReplyTurn != "interrupted" || len(qs[0].Replies) != 0 {
		t.Fatal(qs)
	}
	if _, err := waiter.Pending(); err == nil {
		t.Fatal("spent standby reused")
	}
}
