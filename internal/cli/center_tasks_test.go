package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"manager/internal/board"
	"manager/internal/direct"
	"manager/runtime"
)

func TestPersonalTasksWhileWorking(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	d.session.ID = "ephemeral"
	ch.run = &centerTask{prompt: "Investigate context loss", status: "Working"}
	ch.started = time.Now()
	press(c, "/tasks\rwnAnother direction\r")
	if ch.menu == nil || ch.menu.tasks == nil {
		t.Fatal("no board")
	}
	m := ch.menu.tasks
	if len(m.rows) != 2 || d.session.Pending() != 0 || len(d.batch.parts) != 0 || a.commandReady() {
		t.Fatal(m.rows)
	}
	for _, w := range []int{38, 80, 140} {
		if screen := screenText(t, c, w, 14); !strings.Contains(screen, "Another direction") || !strings.Contains(screen, "memory only") {
			t.Fatal(screen)
		}
	}
	press(c, "j\r")
	if ch.draft.GetText() != ch.run.prompt || ch.menu != nil || ch.run == nil || d.session.Pending() != 0 {
		t.Fatal("focus sent or lost work")
	}
	ch.draft.SetText("draft not a command", true)
	a.draw()
	a.click(a.boardX, 0)
	press(c, "j\r")
	if ch.menu == nil || ch.draft.GetText() != "draft not a command" {
		t.Fatal("overwrote draft")
	}
	press(c, "cj\r")
	b, _ := d.tasks.Load()
	if b.Card(1).State != direct.Parked || b.Focused().ID != 2 || b.Card(3).Text != "draft not a command" || ch.draft.GetText() != "Another direction" {
		t.Fatal(b, ch.draft.GetText())
	}
	a.draw()
	a.click(a.boardX, 0)
	press(c, "n")
	c.handle(tcell.NewEventPaste(true))
	press(c, "q\ry\r/tasks")
	c.handle(tcell.NewEventPaste(false))
	if ch.menu.tasks.editor.GetText() != "q\ny\n/tasks" {
		t.Fatal("paste was not literal")
	}
	press(c, "\rxd\x1bx")
	c.handle(tcell.NewEventPaste(true))
	press(c, "y")
	c.handle(tcell.NewEventPaste(false))
	if len(ch.menu.tasks.rows) != 4 {
		t.Fatal("paste confirmed delete")
	}
	press(c, "y\x1b")
	if ch.menu != nil || !ch.editing || ch.draft.GetText() != "Another direction" || ch.run == nil || d.session.Pending() != 0 || len(d.batch.parts) > 0 {
		t.Fatal("board leaked into chat")
	}
}

func TestShareGoalReview(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	b := offlineCenter(t)
	ch.direct.board = b
	press(b, "bapp\r"+strings.Repeat("a", 64)+"\r")
	if b.client == nil {
		t.Fatal(b.notice)
	}
	ch.turns = []chatTurn{{Prompt: "private request", Reply: "private answer"}}
	ch.draft.SetText("private draft", true)
	a.draw()
	a.click(a.boardX, 0)
	press(c, "nCheck retries\rsapi/queue\r")
	screen := screenText(t, c, 95, 20)
	if !strings.Contains(screen, "Share goal?") || !strings.Contains(screen, "Check retries") || !strings.Contains(screen, "api/queue") || strings.Contains(screen, "private draft") {
		t.Fatal(screen)
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "y")
	c.handle(tcell.NewEventPaste(false))
	b.refresh()
	if len(b.view.Goals) != 0 {
		t.Fatal("paste published")
	}
	addr := b.address
	b.address.Project = "changed"
	press(c, "y")
	if !strings.Contains(ch.menu.tasks.notice, "Board changed") {
		t.Fatal("target not pinned")
	}
	b.address = addr
	press(c, "\x1bsapi/queue\ry")
	if len(b.view.Goals) != 1 || b.view.Goals[0].Text != "Check retries" || b.view.Goals[0].Scope != "api/queue" || b.tab != workTab || ch.draft.GetText() != "private draft" {
		t.Fatal(ch.menu.tasks.notice, b.view)
	}
	press(b, "\rP\x1bPy")
	if len(b.rows) != 1 || b.selected().tag != "parked" {
		t.Fatal(b.rows, b.notice)
	}
	press(b, "\rOy\rDy")
	if b.selected().tag != "done" {
		t.Fatal(b.rows)
	}
	press(b, "onew\rAnother goal\r")
	if len(b.view.Goals) != 2 || b.selected().title != "Another goal" {
		t.Fatal(b.view, b.notice)
	}
	reg, err := runtime.Read(b.client.team.Dir)
	if err != nil || len(reg.Processes) != 0 {
		t.Fatal("publication started work", err)
	}
}

func TestCardActorReview(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	d := c.chat.direct
	d.board = offlineCenter(t)
	press(c, "/tasks\rnoffline prompt\rt\r")
	if d.board.task != nil || !strings.Contains(screenText(t, c, 80, 20), "y send") {
		t.Fatal("missing actor review")
	}
	press(c, "\x1b\x1b")
	if d.board.task != nil {
		t.Fatal("cancel sent")
	}
	press(c, "t\ry")
	if c.chat.menu != nil || d.board.result() == nil {
		t.Fatal("no task")
	}
	press(c, "/tasks\rnnew idea")
	d.board.task.finish(<-d.board.result())
	press(c, "\r")
	if c.chat.menu.tasks.editor != nil || c.chat.menu.tasks.rows[0].Text != "new idea" {
		t.Fatal("reply interrupted edit")
	}
	b, err := d.tasks.Load()
	if err != nil || b.Card(1).State != direct.Sent || !strings.Contains(b.Card(1).Handoff, "succeeded") || d.board.task.reply != "offline reply" {
		t.Fatal(b, err, d.board.task)
	}
}

func TestSharedBoardShortcut(t *testing.T) {
	c := offlineCenter(t)
	team := c.selected().team
	press(c, "bapp\rshared\roapi\rFind bottleneck\r")
	if c.client == nil || len(c.view.Goals) != 1 {
		t.Fatal(c.notice, c.view)
	}
	next := &center{}
	if err := next.connect(team, "codex", "app", "shared"); err != nil {
		t.Fatal(err)
	}
	next.refresh()
	if len(next.view.Goals) != 1 || next.address != c.address {
		t.Fatal(next.view, next.notice)
	}
	if err := next.connect(team, "codex", "different", "shared"); err != nil {
		t.Fatal(err)
	}
	next.refresh()
	if len(next.view.Goals) != 0 || next.address.WorkspaceID == c.address.WorkspaceID {
		t.Fatal("projects shared goals")
	}
}

func TestBoardOverview(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	d := c.chat.direct
	b := offlineCenter(t)
	d.board = b
	press(b, "bapp\rshared\roapi\rSharedGoal\rnapi\rQuestionHere\r")
	press(c, "/board\rnPrivateIdea\r")
	m := d.taskTab
	if m == nil || m.live.pending == nil {
		t.Fatal("missing board")
	}
	m.live.boardResult = <-m.live.pending
	m.live.pending = nil
	got := screenText(t, c, 120, 40)
	for _, text := range []string{"Board", "PrivateIdea", "SharedGoal", "QuestionHere", "On my mind · private", "Shared ·"} {
		if !strings.Contains(got, text) {
			t.Fatal(text)
		}
	}
	b.refresh()
	if len(b.view.Goals) != 1 || b.view.Goals[0].Text != "SharedGoal" {
		t.Fatal("private card leaked")
	}
}

func TestBoardClipAndBookmark(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(120, 28)
	c := a.partner
	ch := c.chat
	ch.direct.session.ID = "0123456789abcdef"
	ch.turns = []chatTurn{{Prompt: "start", Reply: "Keep this idea private"}}
	a.draw()
	pos := -1
	for i, l := range ch.lines {
		if l.turn == 1 {
			pos = i
			break
		}
	}
	if pos < 0 {
		t.Fatal("no source turn")
	}
	left, _ := c.contentBounds(120)
	y := pos + 4
	a.pointer(tcell.NewEventMouse(left, y, tcell.Button1, 0))
	a.pointer(tcell.NewEventMouse(left+4, y, tcell.ButtonNone, 0))
	a.input(tcell.NewEventKey(tcell.KeyCtrlS, 0, 0))
	if ch.menu == nil || ch.menu.tasks.editor.GetText() != "start" {
		t.Fatal("wrong clip", ch.clip)
	}
	press(c, "\r\x1b/save\r")
	if ch.menu == nil || ch.menu.tasks.editor.GetText() != "Keep this idea private" {
		t.Fatal("wrong reply")
	}
	press(c, "\r")
	b, err := ch.direct.tasks.Load()
	if err != nil || len(b.Cards) != 2 || b.Card(1).Turn != 1 || b.Card(2).Session != ch.direct.session.ID || ch.run != nil {
		t.Fatal(b, err)
	}
	ch.turns = append(ch.turns, chatTurn{Prompt: "later", Reply: strings.Repeat("more\n", 60)})
	ch.lines = nil
	press(c, "r")
	s.SetSize(90, 22)
	a.draw()
	if ch.direct.follow || ch.lines[ch.scroll].turn != 1 {
		t.Fatal("lost source after resizing")
	}
}

func TestBoardContributions(t *testing.T) {
	e := board.Mark{Actor: "A", Kind: "finding", GoalID: "g", Text: "first finding"}
	v := board.View{Goals: []board.Goal{{Mark: board.Mark{Text: "Explore", Actor: "You", GoalID: "g"}, Holder: &board.Mark{Actor: "B"}, Evidence: []board.Mark{e}}}, Notes: []board.Mark{e}, Needs: []board.Mark{{Kind: "need", Actor: "B", NeedID: "q", Text: "How?"}, {Kind: "answer", Actor: "A", NeedID: "q", Text: "Try this"}}}
	canvas := boardCanvas{width: 60}
	canvas.workspace(v)
	var text string
	for _, line := range canvas.lines {
		if line.card != -1 {
			t.Fatal("shared row editable")
		}
		text += line.text + "\n"
	}
	if strings.Count(text, "first finding") != 1 || !strings.Contains(text, "B claimed this goal") || !strings.Contains(text, "↳ A: Try this") {
		t.Fatal(text)
	}
}

func TestBoardEmptyAndScroll(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	s.SetSize(120, 20)
	press(c, "/board\r")
	screen := screenText(t, c, 120, 20)
	for _, absent := range []string{"0 cards", "IN PROGRESS", "On my mind", "Parked", "Needs attention", "Marked done"} {
		if strings.Contains(screen, absent) {
			t.Fatal(screen)
		}
	}
	press(c, strings.Repeat("na private note\r", 20))
	a.draw()
	p, _ := c.panel(120)
	a.pointer(tcell.NewEventMouse(p.right, 6, tcell.WheelDown, 0))
	a.draw()
	m := c.chat.menu.tasks
	press(c, "d")
	if m.first == 0 || m.rows[0].State != direct.Idea {
		t.Fatal("scroll redirected an action")
	}
}
