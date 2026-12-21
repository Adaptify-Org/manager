package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func TestUsageTabDuringTurn(t *testing.T) {
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("KB_OPENAI_BASE_URL", "http://localhost:1/v1")
	t.Setenv("KB_API_KEY_OPENAI", "fixture-token")
	t.Setenv("MANAGER_BASE_URL", "")
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	ch.run = &centerTask{prompt: "current prompt", status: "Waiting"}
	ch.started = time.Now()
	press(c, "/usage all\r")
	if d.panelTab() != usageTab || d.usage.pending == nil || len(d.commands) != 0 {
		t.Fatal("usage did not open during turn")
	}
	finish := func() {
		t.Helper()
		select {
		case text := <-d.usage.pending:
			d.usage.text = text
			d.usage.pending = nil
		case <-time.After(2 * time.Second):
			t.Fatal("no usage snapshot")
		}
	}
	finish()
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "streamed answer"}})
	for _, w := range []int{79, 80, 100, 150} {
		got := screenText(t, c, w, 26)
		if !strings.Contains(got, "Gateway ") || !strings.Contains(got, "No recorded usage") || strings.Contains(got, "fixture-token") || strings.Contains(got, "streamed answer") != (w >= 80) {
			t.Fatalf("width %d: %s", w, got)
		}
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	ch.draft.SetText("my draft", true)
	for _, w := range []int{80, 100, 150} {
		s.SetSize(w, 26)
		a.draw()
		p, _ := c.panel(w)
		a.click(p.right, 1)
		a.draw()
		if d.panelTab() != agentTab {
			t.Fatal("cannot return to Agent")
		}
		a.click(p.right+usageTab*p.tabWidth()+2, 1)
		a.draw()
		if d.panelTab() != usageTab || ch.draft.GetText() != "my draft" || a.focusLabel() != "NORMAL · Usage" {
			t.Fatalf("width %d, tab %d, focus %s", w, d.panelTab(), a.focusLabel())
		}
		finish()
	}
	a.draw()
	p, _ := c.panel(150)
	a.click(p.right+p.panelWidth-2, 1)
	if ch.inspect != nil || d.dock != nil {
		t.Fatal("Hide overlaps Usage")
	}
}

func TestUsagePlanReview(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	a, s := testApp(t)
	s.SetSize(100, 26)
	c := a.partner
	ch := c.chat
	u := &ch.direct.usage
	press(c, "/usage all\r")
	u.text = <-u.pending
	u.pending = nil
	a.draw()
	prior := ch.inspect
	if u.plans != nil || prior == nil {
		t.Fatal("automatic network check")
	}
	press(c, "r")
	if ch.inspect == nil || !ch.inspect.checkPlans || ch.dialog().title == "" {
		t.Fatal("missing confirmation")
	}
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if ch.inspect != prior || u.plans != nil || u.approved {
		t.Fatal("Enter should cancel and return to Usage")
	}
	a.draw()
	p, _ := c.panel(100)
	a.click(p.right+3, 24)
	if ch.inspect == nil || !ch.inspect.checkPlans {
		t.Fatal("button missed")
	}
	press(c, "y")
	if ch.inspect != prior || u.plans == nil || !u.approved {
		t.Fatal("check did not run")
	}
	select {
	case report := <-u.plans:
		if !strings.Contains(report, "No private") {
			t.Fatal(report)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no check result")
	}
	u.plans = nil
	u.report = "Claude abc… · 123456\n5h  79% left\n7d  83% left"
	u.checked = time.Now()
	got := screenText(t, c, 80, 26)
	if !strings.Contains(got, "79% left") || !strings.Contains(got, "Saved chat tokens") || !strings.Contains(got, "Recheck") {
		t.Fatal(got)
	}
	// Rechecks should start immediately, but never overlap or steal focus.
	prior.scroll = 5
	press(c, "r")
	if ch.inspect != prior || prior.scroll != 0 || u.plans == nil || ch.dialog().title != "" {
		t.Fatal("keyboard recheck did not run directly")
	}
	pending := u.plans
	press(c, "r")
	if u.plans != pending {
		t.Fatal("overlapping check")
	}
	<-pending
	u.plans = nil
	ch.focusChat(true)
	ch.draft.SetText("preserve me", true)
	a.draw()
	a.click(p.right+3, 24)
	if u.plans == nil || ch.inspect != nil || !ch.editing || ch.draft.GetText() != "preserve me" {
		t.Fatal("mouse recheck interrupted chat")
	}
	<-u.plans
	ch.direct.restorePanel(direct.PanelLayout{Hidden: true})
	if ch.direct.usage.approved {
		t.Fatal("approval leaked to another chat")
	}

}
