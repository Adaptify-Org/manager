package cli

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
	"manager/internal/harness"
)

// Verifies: S2.7.6. i always edits the pane that owns focus.
func TestLocalPaneModes(t *testing.T) {
	for _, width := range []int{55, 120} {
		a, s := testApp(t)
		s.SetSize(width, 30)
		ch := a.partner.chat
		ch.draft.SetText("chat draft", true)
		key := func(k tcell.Key) { a.input(tcell.NewEventKey(k, 0, 0)); a.draw() }
		check := func(label string) {
			t.Helper()
			a.draw()
			if got := a.focusLabel(); got != label || ch.draft.GetText() != "chat draft" || len(ch.direct.batch.parts) > 0 {
				t.Fatalf("want %s got %s draft %q", label, got, ch.draft.GetText())
			}
		}
		a.partner.openTasks()
		check("NORMAL · Board")
		paneType(a, "iprivate note")
		check("WRITE · Board")
		key(tcell.KeyEscape)
		check("NORMAL · Board")
		if ch.pausedIdea == nil || len(ch.menu.tasks.rows) != 0 {
			t.Fatal("Esc saved or lost note")
		}
		key(tcell.KeyEscape)
		check("WRITE · Chat")
		a.partner.openTasks()
		paneType(a, "i")
		check("WRITE · Board")
		key(tcell.KeyEnter)
		check("NORMAL · Board")
		if ch.pausedIdea != nil || len(ch.menu.tasks.rows) != 1 || ch.menu.tasks.rows[0].Text != "private note" {
			t.Fatal("board note did not resume")
		}
		a.partner.selectPanel(agentTab)
		check("NORMAL · Agent")
		for _, desc := range []string{"Read docs", "Run tests"} {
			ch.direct.activity.record(time.Now(), &harness.Call{Name: "shell", Description: desc})
			ch.direct.activity.finish(time.Now(), direct.Update{ToolDone: true})
		}
		paneType(a, "i")
		check("WRITE · Agent")
		a.input(tcell.NewEventPaste(true))
		paneType(a, "TESTS")
		a.input(tcell.NewEventPaste(false))
		check("WRITE · Agent")
		if a.applyHover() || ch.panelTabsAvailable() {
			t.Fatal("filter lost protection")
		}
		key(tcell.KeyEnter)
		check("NORMAL · Agent")
		got := screenText(t, a.partner, width, 30)
		if !strings.Contains(got, "Run tests") || strings.Contains(got, "Read docs") {
			t.Fatal(got)
		}
		key(tcell.KeyEscape)
		check("NORMAL · Agent")
		focusClick(t, a, "agentFilter")
		check("WRITE · Agent")
		paneType(a, "hjkl")
		key(tcell.KeyEscape)
		check("NORMAL · Agent")
		key(tcell.KeyEscape)
		check("WRITE · Chat")
	}
}

func TestShellPaneModes(t *testing.T) {
	a, p := testTerminal(t)
	key := func(k tcell.Key) { a.input(tcell.NewEventKey(k, 0, 0)); a.draw() }
	key(tcell.KeyEscape)
	if a.focusLabel() != "NORMAL · Terminal" {
		t.Fatal(a.focusLabel())
	}
	a.input(tcell.NewEventPaste(true))
	paneType(a, "echo invisible")
	key(tcell.KeyEnter)
	a.input(tcell.NewEventPaste(false))
	paneType(a, "echo WRONG")
	key(tcell.KeyEnter)
	paneType(a, "iecho RIGHT-$$")
	key(tcell.KeyEnter)
	waitPane(t, p, "RIGHT-"+strconv.Itoa(p.cmd.Process.Pid))
	if text := terminalText(p); strings.Contains(text, "WRONG") || strings.Contains(text, "invisible") {
		t.Fatal(text)
	}
	if a.focusLabel() != "INPUT · Terminal" {
		t.Fatal(a.focusLabel())
	}
	a.draw()
	top, _ := a.paneLayout(100, 30)
	click := func() {
		t.Helper()
		for _, b := range a.dock.buttons {
			if b.action == "mode" {
				a.input(tcell.NewEventMouse(b.start, top, tcell.Button1, 0))
				a.input(tcell.NewEventMouse(b.start, top, tcell.ButtonNone, 0))
				a.draw()
				return
			}
		}
		t.Fatal("missing mode button")
	}
	click()
	if !p.normal {
		t.Fatal("mouse did not enter normal")
	}
	click()
	if p.normal {
		t.Fatal("mouse did not resume input")
	}
	p.mu.Lock()
	_, _ = p.em.Write([]byte("\x1b[?1049h"))
	p.mu.Unlock()
	if !p.altScreen() {
		t.Fatal("not in alternate screen")
	}
	key(tcell.KeyEscape)
	if p.normal {
		t.Fatal("stole full-screen application Escape")
	}
}
