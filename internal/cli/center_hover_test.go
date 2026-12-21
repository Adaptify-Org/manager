package cli

import (
	"testing"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func TestWorkspaceHover(t *testing.T) {
	a, shell := testTerminal(t)
	ch := a.partner.chat
	ch.draft.SetText("preserved", true)
	hover := func(x, y int, want paneID) {
		t.Helper()
		before := a.pane()
		if !a.trackHover(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0)) || a.pane() != before {
			t.Fatal("motion should wait")
		}
		if !a.applyHover() || a.pane() != want {
			t.Fatalf("pointer %d,%d: got %d want %d", x, y, a.pane(), want)
		}
		a.draw()
	}
	esc := func() { a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0)); a.draw() }

	hover(7, 4, chatPane)
	if !ch.editing {
		t.Fatal("lost Chat mode")
	}
	esc()
	ch.direct.dock = &signatureView{page: "context", live: true}
	a.draw()
	hover(90, 5, sidePane)
	if ch.inspect == nil {
		t.Fatal("agent not focused")
	}
	hover(7, 24, shellPane)
	hover(7, 5, chatPane)
	if ch.editing || ch.draft.GetText() != "preserved" || shell.exited() {
		t.Fatal("lost draft, mode or shell")
	}
	a.partner.openTasks()
	a.draw()
	board := ch.direct.taskTab
	hover(5, 5, chatPane)
	hover(90, 5, sidePane)
	if ch.menu == nil || ch.menu.tasks != board || ch.direct.taskTab != board {
		t.Fatal("hover switched tabs")
	}
	hover(5, 5, chatPane)
	hover(8, 24, shellPane)
	hover(8, 5, chatPane)
	if ch.editing || ch.draft.GetText() != "preserved" {
		t.Fatal("hover changed normal mode")
	}
}

func TestHoverGuards(t *testing.T) {
	a, _ := testTerminal(t)
	a.focusPane(chatPane)
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	ch := a.partner.chat
	ch.direct.dock = &signatureView{page: "context", live: true}
	a.draw()
	panel, _ := a.partner.panel(100)
	header, _ := a.paneLayout(100, 30)
	move := func(x, y int) bool { return a.trackHover(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0)) }
	for _, pt := range [][2]int{{90, 0}, {90, 1}, {panel.right - 2, 5}, {8, header - 1}, {80, header}, {1, 24}} {
		move(pt[0], pt[1])
		if a.applyHover() {
			t.Fatal("hover on control", pt)
		}
	}
	move(8, 24)
	move(5, 5)
	if a.applyHover() {
		t.Fatal("crossing pane stole focus")
	}
	move(8, 24)
	paneType(a, "idraft")
	if a.applyHover() || ch.draft.GetText() != "draft" {
		t.Fatal("typing redirected")
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	move(8, 24)
	ch.direct.clarify = &direct.Clarification{Question: "Proceed?"}
	if a.applyHover() {
		t.Fatal("question ignored")
	}
	ch.direct.clarify = nil
	a.input(tcell.NewEventPaste(true))
	move(8, 24)
	if a.applyHover() {
		t.Fatal("paste interrupted")
	}
	a.input(tcell.NewEventPaste(false))
	a.workspace.picking = true
	move(8, 24)
	if a.applyHover() || !a.workspace.picking {
		t.Fatal("pane picker interrupted")
	}
	a.workspace.picking = false
	ch.openCommands()
	move(8, 24)
	if a.applyHover() || ch.menu == nil {
		t.Fatal("menu interrupted")
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	a.input(tcell.NewEventMouse(panel.right-2, 4, tcell.Button1, 0))
	if move(8, 24) {
		t.Fatal("divider release swallowed")
	}
	a.input(tcell.NewEventMouse(panel.right-2, 4, tcell.ButtonNone, 0))
	a.dock.collapsed = true
	move(8, 29)
	if a.applyHover() || !a.dock.collapsed {
		t.Fatal("reopened collapsed terminal")
	}
}

// Verifies: S2.7.6. Focus moves but the input mode follows it.
func TestInputFollowsMouse(t *testing.T) {
	a, _ := testTerminal(t)
	ch := a.partner.chat
	ch.direct.dock = &signatureView{page: "context", live: true}
	a.draw()
	move := func(x, y int, want string) {
		t.Helper()
		a.trackHover(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
		if !a.applyHover() || a.focusLabel() != want {
			t.Fatalf("want %s got %s", want, a.focusLabel())
		}
		a.draw()
	}
	move(8, 5, "WRITE · Chat")
	paneType(a, "draft")
	a.click(8, 4)
	if !ch.editing {
		t.Fatal("click cancelled input")
	}
	move(90, 5, "NORMAL · Agent")
	move(7, 24, "NORMAL · Terminal")
	move(90, 5, "NORMAL · Agent")
	move(7, 5, "NORMAL · Chat")
	if ch.draft.GetText() != "draft" {
		t.Fatal("read-only agent lost draft")
	}
	a.partner.openTasks()
	a.partner.chat.focusChat(true)
	a.draw()
	a.trackHover(tcell.NewEventMouse(90, 5, tcell.ButtonNone, 0))
	if a.applyHover() || a.focusLabel() != "WRITE · Chat" {
		t.Fatal("Board stole typing on hover")
	}
	a.click(90, 5)
	if a.focusLabel() != "NORMAL · Board" || ch.menu.tasks.editor != nil {
		t.Fatal("Board click opened an editor")
	}
	paneType(a, "inote")
	move(8, 5, "WRITE · Chat")
	a.click(90, 5)
	if ch.menu.tasks.editor != nil {
		t.Fatal("resumed without explicit action")
	}
	paneType(a, "i")
	if ch.menu.tasks.editor.GetText() != "note" || ch.draft.GetText() != "draft" {
		t.Fatal("draft lost")
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	move(8, 5, "NORMAL · Chat")
	move(8, 24, "NORMAL · Terminal")
}
