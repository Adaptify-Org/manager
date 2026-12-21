package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"manager/internal/board"
	"manager/runtime"
)

func TestWorkQuestionPane(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MANAGER_HOME", home)
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"-p", "local", "compose", "apply", "../../examples/swarm/compose.yaml"}); err != nil {
		t.Fatal(err)
	}
	team, err := selectPartnerTeam("local")
	if err != nil {
		t.Fatal(err)
	}
	b := &center{}
	if err := b.connect(team.Project, "steward", "work", "shared"); err != nil {
		t.Fatal(err)
	}
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.direct.board = b
	ch.draft.SetText("unrelated private draft", true)
	c.openTasks()
	press(c, "nKeep work running\rs.\ry")
	m := ch.menu.tasks
	if len(m.rows) != 1 || !m.rows[0].Work.Valid() {
		t.Fatal(m.notice, m.rows)
	}
	ref := m.rows[0].Work
	press(c, "\x1b")
	ch.direct.board = &center{} // reopen by the persisted private reference, no selected Board
	c.openTasks()
	press(c, "\r")
	if ch.menu.tasks.work != nil || ch.run != nil {
		t.Fatal("Enter reached a hidden private bookmark")
	}
	press(c, "P\r")
	m = ch.menu.tasks
	if m.work == nil || m.work.ref != ref {
		t.Fatal("cannot reopen", m.notice)
	}
	press(c, "aedda\rCheck terminal loss\r")
	if m.work.post == nil || !strings.Contains(m.work.preview, "offline") {
		t.Fatal(m.notice, m.work.preview)
	}
	press(c, "y")
	if len(m.work.questions) != 1 {
		t.Fatal(m.notice, m.work.questions)
	}
	id := m.work.questions[0].Request.NeedID
	press(c, "Q\r")
	if !m.work.closing {
		t.Fatal("no closure review", m.notice)
	}
	if screen := screenText(t, c, 105, 24); !strings.Contains(screen, "Close this shared question?") || !strings.Contains(screen, "Check terminal loss") || strings.Contains(screen, "unrelated private draft") {
		t.Fatal(screen)
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "y")
	c.handle(tcell.NewEventPaste(false))
	if !m.work.closing || len(m.work.questions) != 1 {
		t.Fatal("paste closed question")
	}
	if _, err := b.client.OperatorNeed(b.address, "", board.Input{Answer: &board.Answer{ID: id, Text: "Later evidence"}}); err != nil {
		t.Fatal(err)
	}
	press(c, "y")
	if !strings.Contains(m.notice, "changed") {
		t.Fatal(m.notice)
	}
	press(c, "\x1bQ")
	if text := m.work.questionText(); !strings.Contains(text, "Later evidence") {
		t.Fatal(text)
	}
	press(c, "\ry")
	view, err := b.client.BoardSnapshot(b.address)
	if err != nil || len(view.Needs) != 0 || view.Goals[0].State != "open" || len(view.Goals[0].Journal) != 3 || ch.draft.GetText() != "unrelated private draft" || ch.run != nil {
		t.Fatal(err, view, m.notice)
	}
}

func TestWorkQuestionSummary(t *testing.T) {
	g := board.Goal{Mark: board.Mark{GoalRevision: 2}, State: "open"}
	q := runtime.WorkQuestion{Request: board.Mark{Actor: "@user", To: "edda", GoalRevision: 1}, ReplyTurn: "interrupted"}
	if s := questionSummary(q, g); !strings.Contains(s, "earlier objective") || !strings.Contains(s, "effect unknown") || strings.Contains(s, "verified") {
		t.Fatal(s)
	}
	q.ReplyTurn = "finished"
	if s := questionSummary(q, g); !strings.Contains(s, "without a reply") {
		t.Fatal(s)
	}
}
