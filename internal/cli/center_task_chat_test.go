package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func TestBoardBrowseAndPrivateChatLink(t *testing.T) {
	app, b := pinFixture(t)
	c := app.partner
	ch, d := c.chat, c.chat.direct
	ch.draft.SetText("unsent", true)
	ch.turns = []chatTurn{{Prompt: "one\n\nYou (while working): two", Reply: "private answer"}}
	before, err := b.client.BoardSnapshot(b.address)
	if err != nil {
		t.Fatal(err)
	}
	d.restorePanel(direct.PanelLayout{})
	app.draw()
	p, _ := c.panel(80)
	app.click(p.right+p.tabWidth()+1, 1)
	if ch.menu == nil || ch.menu.tasks == nil || ch.menu.tasks.editor != nil || app.focusLabel() != "NORMAL · Board" {
		t.Fatal("tab click created a note")
	}
	ready := func() *taskMenu {
		t.Helper()
		m := ch.menu.tasks
		if m.live.pending != nil {
			m.live.boardResult = <-m.live.pending
			m.live.pending = nil
		}
		var screen strings.Builder
		m.drawOverview(ch, func(_ int, _ tcell.Style, s string) { screen.WriteString(s + "\n") }, tcell.StyleDefault, tcell.StyleDefault, 44, 21)
		for _, raw := range []string{"New idea", "On my mind", "Last request", "while working", "private answer", "unsent", "Notes · private"} {
			if strings.Contains(screen.String(), raw) {
				t.Fatal(screen.String())
			}
		}
		return m
	}
	m := ready()
	press(c, "j\rl")
	if m.work == nil || !strings.Contains(m.work.preview, "Private bookmark") || len(m.rows) != 0 {
		t.Fatal("missing private review")
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "y")
	c.handle(tcell.NewEventPaste(false))
	if len(m.rows) != 0 {
		t.Fatal("paste confirmed a link")
	}
	press(c, "\x1b")
	if m.editor != nil || len(m.rows) != 0 {
		t.Fatal("cancel wrote a link")
	}
	press(c, "ly")
	if len(m.rows) != 1 || m.rows[0].Session != d.session.ID || m.rows[0].Text != "Second outcome" || m.rows[0].Work.Goal != before.Goals[1].GoalID {
		t.Fatal(m.rows, m.notice)
	}
	press(c, "lyr")
	if ch.menu != nil || !ch.editing || ch.draft.GetText() != "unsent" {
		t.Fatal("lost draft or did not return to conversation")
	}
	c.openTasks()
	m = ready()
	if m.notes || len(m.rows) != 1 || !strings.Contains(screenText(t, c, 105, 24), "This chat") {
		t.Fatal("missing local association", m.rows)
	}
	press(c, "j\r")
	if m.work == nil || !strings.Contains(screenText(t, c, 105, 24), "Linked to this chat") {
		t.Fatal("lost bookmark")
	}
	after, err := b.client.BoardSnapshot(b.address)
	if err != nil || !reflect.DeepEqual(before, after) || ch.run != nil {
		t.Fatal("private action changed shared work", err)
	}
}

func TestWorkChatReviewRevalidates(t *testing.T) {
	app, b := pinFixture(t)
	c := app.partner
	c.openTasks()
	m := c.chat.menu.tasks
	m.live.boardResult = <-m.live.pending
	m.live.pending = nil
	app.draw()
	press(c, "\rl")
	if m.work == nil || m.work.preview == "" {
		t.Fatal("no review")
	}
	edit, err := b.client.ReviewWork(b.address, m.work.ref.Goal, 1, "revise", "", "Revised intent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = edit.Confirm(); err != nil {
		t.Fatal(err)
	}
	press(c, "y")
	if len(m.rows) != 0 || !strings.Contains(m.notice, "changed") {
		t.Fatal("accepted superseded intent", m.notice)
	}
}
