package cli

import (
	"context"
	"github.com/gdamore/tcell/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testTerminal(t *testing.T) (*terminalApp, *paneShell) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", t.TempDir())
	a, s := testApp(t)
	s.SetSize(100, 30)
	a.draw()
	a.input(tcell.NewEventMouse(a.terminalX, 0, tcell.Button1, 0))
	a.input(tcell.NewEventMouse(a.terminalX, 0, tcell.ButtonNone, 0))
	a.draw()
	if len(a.dock.tabs) != 1 || !a.dock.focus {
		t.Fatal("terminal not opened")
	}
	t.Cleanup(a.dock.stop)
	return a, a.dock.tabs[0]
}
func terminalText(p *paneShell) string { p.mu.Lock(); defer p.mu.Unlock(); return p.em.String() }
func waitPane(t *testing.T, p *paneShell, match string) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		if strings.Contains(terminalText(p), match) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("missing %q: %q", match, terminalText(p))
}
func paneType(a *terminalApp, s string) {
	for _, r := range s {
		a.input(tcell.NewEventKey(tcell.KeyRune, r, 0))
	}
}
func TestPaneInteractive(t *testing.T) {
	a, p := testTerminal(t)
	ch := a.partner.chat
	ch.draft.SetText("preserved", true)
	enter := tcell.NewEventKey(tcell.KeyEnter, 0, 0)
	toggle := tcell.NewEventKey(tcell.KeyCtrlRightSq, 0, 0)
	paneType(a, "stty -echo; echo WAIT-$$; read secret; stty echo; echo DONE-$$")
	a.input(enter)
	waitPane(t, p, "WAIT-"+strconv.Itoa(p.cmd.Process.Pid))
	a.input(tcell.NewEventPaste(true))
	paneType(a, "private-token")
	a.input(tcell.NewEventPaste(false))
	a.input(enter)
	waitPane(t, p, "DONE-"+strconv.Itoa(p.cmd.Process.Pid))
	if strings.Contains(terminalText(p), "private-token") || ch.draft.GetText() != "preserved" || p.access != 0 {
		t.Fatal("secret exposed")
	}
	paneType(a, "sleep 15")
	a.input(enter)
	time.Sleep(100 * time.Millisecond)
	if a.input(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0)) {
		t.Fatal("interrupted chat")
	}
	paneType(a, "echo ALIVE-$$")
	a.input(enter)
	waitPane(t, p, "ALIVE-"+strconv.Itoa(p.cmd.Process.Pid))
	a.input(toggle)
	if a.dock.focus {
		t.Fatal("focus")
	}
	a.draw()
	for _, btn := range a.dock.buttons {
		if btn.action == "chat" || btn.action == "share" {
			t.Fatal("chat control in docked terminal")
		}
	}
	top, _ := a.paneLayout(100, 30)
	a.input(tcell.NewEventMouse(2, top+1, tcell.Button1, 0))
	a.input(tcell.NewEventMouse(97, 29, tcell.ButtonNone, 0))
	copied := string(a.frame.Screen.(tcell.SimulationScreen).GetClipboardData())
	if !strings.Contains(copied, "ALIVE-") || strings.Contains(copied, "│") || ch.draft.GetText() != "preserved" || ch.run != nil {
		t.Fatal("terminal selection changed draft or crossed border")
	}
	a.openTerminal(true)
	a.draw()
	if len(a.dock.tabs) != 2 || a.dock.index != 1 {
		t.Fatal("tabs")
	}
	a.closeTerminal()
	if !a.dock.closing {
		t.Fatal("missing confirmation")
	}
	a.closeTerminal()
	if a.dock.tabs[0] != p || p.exited() {
		t.Fatal("wrong shell closed")
	}
}
func TestPaneShare(t *testing.T) {
	a, p := testTerminal(t)
	a.dock.focus = false
	a.draw()
	request := func(cmd string) *terminalRequest {
		r := &terminalRequest{ctx: context.Background(), tab: p, command: cmd, answer: make(chan string, 1)}
		a.receiveTerminalRequest(r)
		return r
	}
	if !strings.Contains(<-request("").answer, "unavailable") {
		t.Fatal("private")
	}
	p.access = 1
	if !strings.Contains(<-request("echo unsafe").answer, "rejected") {
		t.Fatal("read only")
	}
	r := request("")
	a.draw()
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if a.dock.review != r {
		t.Fatal("Enter approved snapshot")
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	if !strings.Contains(<-r.answer, "declined") {
		t.Fatal("cancel")
	}
	p.access = 2
	if !strings.Contains(<-request("echo a\r").answer, "rejected") {
		t.Fatal("injected return")
	}
	r = request("echo SAFE-$$")
	a.draw()
	a.input(tcell.NewEventMouse(92, 29, tcell.Button1, 0))
	if !strings.Contains(<-r.answer, "not submitted") {
		t.Fatal("proposal")
	}
	waitPane(t, p, "SAFE-$$")
	if strings.Contains(terminalText(p), "SAFE-"+strconv.Itoa(p.cmd.Process.Pid)) {
		t.Fatal("executed proposal")
	}
}
