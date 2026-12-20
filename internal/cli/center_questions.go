package cli

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	"manager/internal/board"
	"manager/runtime"
)

// Keep runtime facts on the operator's screen, out of shared excerpts and
// private model requests. Neither a turn nor an answer settles a goal.
func questionSummary(q runtime.WorkQuestion, goal board.Goal) string {
	n := q.Request
	var fields []string
	actor := n.Actor
	if n.To != "" {
		actor += " → " + n.To
	}
	fields = append(fields, fmt.Sprintf("r%d · %s", n.GoalRevision, actor))
	if n.GoalRevision != goal.GoalRevision {
		fields = append(fields, "earlier objective")
	}
	if len(q.Replies) > 0 {
		fields = append(fields, fmt.Sprintf("%d replies", len(q.Replies)))
		if len(q.Replies) == 1 {
			fields[len(fields)-1] = "1 reply"
		}
	}
	if n.To != "" && q.ReplyTurn == "" && len(q.Replies) == 0 {
		if n.GoalRevision != goal.GoalRevision || goal.State != "open" {
			fields = append(fields, "not active")
		} else {
			fields = append(fields, "awaiting reply · no turn recorded")
		}
	}
	for _, step := range []struct{ name, state string }{{"reply", q.ReplyTurn}, {"return", q.ReturnTurn}} {
		switch step.state {
		case "interrupted":
			fields = append(fields, step.name+" interrupted · effect unknown")
		case "finished":
			if step.name == "reply" && len(q.Replies) == 0 {
				fields = append(fields, "turn finished without a reply")
			} else {
				fields = append(fields, step.name+" turn finished")
			}
		case "failed", "running":
			fields = append(fields, step.name+" turn "+step.state)
		}
	}
	return strings.Join(fields, " · ")
}

func (w *workPane) openQuestions() string {
	if len(w.questions) == 0 {
		return ""
	}
	var s strings.Builder
	fmt.Fprintf(&s, "Open questions: %d · Q review\n", len(w.questions))
	for _, q := range w.questions {
		fmt.Fprintf(&s, "#%s · %s\n", q.Request.NeedID, questionSummary(q, w.goals[w.index]))
	}
	return s.String()
}

func (m *taskMenu) questionKey(d *harnessView, key string, mods tcell.ModMask) {
	w := m.work
	switch key {
	case "Esc", "q":
		if w.closing {
			w.closing = false
		} else {
			w.mode = ""
		}
		m.scroll = 0
	case "Down", "j":
		m.scroll++
	case "Up", "k":
		m.scroll = max(0, m.scroll-1)
	case "Right", "l", "Left", "h":
		if !w.closing {
			delta := 1
			if key == "Left" || key == "h" {
				delta = -1
			}
			w.question = (w.question + delta + len(w.questions)) % len(w.questions)
			m.scroll = 0
		}
	case "Enter":
		if w.questions[w.question].Busy() {
			m.notice = "Turn in progress · Esc then R refresh"
			return
		}
		w.closing = true
		m.scroll = 0
	case "y":
		if !w.closing || mods&(tcell.ModAlt|tcell.ModCtrl) != 0 {
			return
		}
		if err := w.check(d); err != nil {
			m.notice = err.Error()
			return
		}
		q := w.questions[w.question]
		if err := w.link.ResolveQuestion(w.addr, w.goals[w.index].Mark, q); err != nil {
			w.closing = false
			m.notice = err.Error()
			return
		}
		w.mode, w.closing = "", false
		m.scroll = 0
		m.notice = "Closed #" + q.Request.NeedID + " · objective unchanged"
		if err := w.refresh(d, false); err != nil {
			m.work = nil
			m.notice += " · reopen to refresh"
		}
	}
}

func (w *workPane) questionText() string {
	var s strings.Builder
	q, g := w.questions[w.question], w.goals[w.index]
	if w.closing {
		s.WriteString("Close this shared question? Visible to Board readers. No new turn. Does not verify or complete the work.\n\n")
	}
	fmt.Fprintf(&s, "#%s · %s\n", q.Request.NeedID, questionSummary(q, g))
	for _, old := range g.Prior {
		if old.GoalRevision == q.Request.GoalRevision {
			fmt.Fprintf(&s, "Earlier objective: %s\n", old.Text)
		}
	}
	fmt.Fprintf(&s, "Current #%s r%d: %s\n\n%s: %s", g.GoalID, g.GoalRevision, g.Text, q.Request.Actor, q.Request.Text)
	for _, r := range q.Replies {
		fmt.Fprintf(&s, "\n%s: %s", r.Actor, r.Text)
	}
	return s.String()
}
