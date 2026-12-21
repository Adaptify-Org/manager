package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
	"manager/internal/harness"
)

func traceFixture(t *testing.T) (*terminalApp, *center) {
	t.Helper()
	a, b := pinFixture(t)
	c := a.partner
	d := c.chat.direct
	c.openTasks()
	m := d.taskTab
	m.live.boardResult = <-m.live.pending
	m.live.pending = nil
	d.workspace = &boardEnvironment{root: boardRoot{dir: "/Editor"}, view: &checkoutView{branch: "topic", changes: []pathChange{{".M", "menu.go"}, {"??", "unrelated"}}, total: 2}}
	d.workStore = &direct.WorkStore{}
	d.ctx = t.Context()
	d.localSessions = []direct.SessionPresence{{ID: d.session.ID, Directory: "/Editor"}, {ID: "8888888888888888", Directory: "/Website"}}
	a.frame.Screen.(tcell.SimulationScreen).SetSize(140, 32)
	a.draw()
	return a, b
}

func TestPrivateTurnReview(t *testing.T) {
	a, b := traceFixture(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	m := d.taskTab
	press(c, "\rtKeep the draft\r")
	if m.work == nil || m.work.attempt == nil || m.work.preview == "" {
		t.Fatal(m.notice)
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "y")
	c.handle(tcell.NewEventPaste(false))
	if ch.run != nil || len(d.links.Entries) != 0 {
		t.Fatal("paste sent turn")
	}
	d.session.Model = "different"
	press(c, "y")
	if !strings.Contains(m.notice, "changed") || ch.run != nil {
		t.Fatal("retargeted model", m.notice)
	}
	d.session.Model = "fixture"
	ref := m.work.ref
	edit, err := b.client.ReviewWork(b.address, ref.Goal, 1, "revise", "", "Changed intent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = edit.Confirm(); err != nil {
		t.Fatal(err)
	}
	press(c, "y")
	if !strings.Contains(m.notice, "changed") || ch.run != nil || len(d.links.Entries) != 0 {
		t.Fatal("superseded objective sent", m.notice)
	}
	press(c, "\x1b")
	if m.editor == nil || m.editor.GetText() != "Keep the draft" {
		t.Fatal("review lost draft")
	}
	press(c, "\x1bRt")
	if m.editor == nil || m.editor.GetText() != "" {
		t.Fatal("draft followed changed intent")
	}
	press(c, "@image:private\r")
	if m.work.preview != "" || m.editor == nil {
		t.Fatal("implicit attachment")
	}
	press(c, "\x1b")
	d.links = direct.WorkLog{Entries: []direct.WorkEntry{{Work: ref, Intent: 1, Session: d.session.ID, Turn: 2, Results: []direct.WorkResult{{Status: "exit", Tool: "go test"}}}}}
	m.live.view.Goals = m.work.goals
	if !strings.Contains(m.work.linkSummary(d), "earlier") || len(m.localSummaries(d)) != 0 {
		t.Fatal("old result counted on revised work")
	}
	changed := ref
	changed.Actor = "edda"
	d.links.Entries[0].Work = changed
	if len(m.work.entries(d)) != 0 || len(m.chatGoals(d, d.session.ID)) != 0 {
		t.Fatal("crossed reader boundary")
	}
}

func TestPrivateFileReview(t *testing.T) {
	a, b := traceFixture(t)
	c := a.partner
	d := c.chat.direct
	m := d.taskTab
	press(c, "\rC")
	a.draw()
	press(c, "gjjL")
	if m.work == nil || m.work.attach == nil || m.work.attach.Path != "menu.go" || strings.Contains(m.work.preview, "unrelated") {
		t.Fatal("wrong source", m.notice)
	}
	d.workspace.view.changes = d.workspace.view.changes[1:]
	press(c, "y")
	if !strings.Contains(m.notice, "changed") || len(d.links.Entries) != 0 {
		t.Fatal("retargeted changed file")
	}
	if strings.Contains(workExcerpt(m.work.goals[m.work.index]), "menu.go") {
		t.Fatal("leaked link into model excerpt")
	}
	d.workspace.view.changes = append(d.workspace.view.changes, pathChange{".M", "menu.go"})
	edit, err := b.client.ReviewWork(b.address, m.work.ref.Goal, 1, "revise", "", "New intent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = edit.Confirm(); err != nil {
		t.Fatal(err)
	}
	press(c, "y")
	if !strings.Contains(m.notice, "changed") || len(d.links.Entries) != 0 {
		t.Fatal("accepted stale task")
	}
}

func TestBoardChatRail(t *testing.T) {
	a, _ := traceFixture(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	m := d.taskTab
	ch.closeTasks()
	ch.draft.SetText("preserve my draft", true)
	d.recents = []direct.RecentChat{{ID: "2222222222222222", Updated: time.Now()}}
	m.rows = []direct.TaskCard{{ID: 1, Session: d.session.ID, Work: m.shared, State: direct.Idea, Text: "DO NOT DISPLAY"}}
	for _, width := range []int{38, 60, 80, 119, 120, 164} {
		got := screenText(t, c, width, 25)
		if strings.Contains(got, "Browse chats") != (width >= 120) || strings.Contains(got, "DO NOT DISPLAY") || !strings.Contains(got, "preserve my draft") {
			t.Fatal(width, got)
		}
	}
	a.draw()
	p, _ := c.panel(140)
	if p.left != workspaceInset+chatsWidth+3 || p.right+p.panelWidth != 138 {
		t.Fatal(p)
	}
	y := -1
	for row, id := range m.chatHits {
		if id == "2222222222222222" {
			y = row
		}
	}
	if y < 0 {
		t.Fatal("missing saved chat")
	}
	a.click(5, y)
	a.draw()
	if m.nav == nil || m.nav.id != "2222222222222222" || ch.editing {
		t.Fatal("did not select chat")
	}
	press(c, "r")
	if m.nav == nil || ch.draft.GetText() != "preserve my draft" || !strings.Contains(m.notice, "drafts") {
		t.Fatal("draft lost", m.notice)
	}
	a.click(4, 3)
	a.draw()
	press(c, "\r")
	if m.work == nil || m.work.ref != m.shared || ch.run != nil {
		t.Fatal("chat did not open associated work", m.notice)
	}
	a.click(4, 3)
	press(c, "s")
	a.draw()
	p, _ = c.panel(140)
	if p.left != workspaceInset || m.nav == nil {
		t.Fatal("rail did not collapse")
	}
	press(c, "s\x1b\x1b")
	a.draw()
	if ch.draft.GetText() != "preserve my draft" || ch.menu != nil || !ch.editing {
		t.Fatal("lost draft")
	}
}

func TestPrivateAttemptEvents(t *testing.T) {
	a := privateAttempt{}
	now := time.Now()
	exit := 3
	a.observe(direct.Update{Call: &harness.Call{Name: "history", Input: "go test"}}, now)
	a.observe(direct.Update{ToolDone: true, ShellExit: &exit}, now)
	a.observe(direct.Update{Call: &harness.Call{Name: "shell", Input: "go test ./...", Description: "everything passed"}}, now)
	a.observe(direct.Update{ToolDone: true, ShellExit: &exit}, now)
	a.observe(direct.Update{Call: &harness.Call{Name: "shell", Input: "echo x"}}, now)
	a.observe(direct.Update{ToolDone: true, TimedOut: true}, now)
	exit = 0
	r := a.entry.Results
	if len(r) != 2 || r[0].Step != 2 || r[0].At != now || shortResult(r[0]) != "go test · exit 3" || r[1].Status != "timeout" {
		t.Fatal(r)
	}
}
