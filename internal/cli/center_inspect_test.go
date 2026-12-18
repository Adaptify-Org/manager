package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestPartnerLiveInspector(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	cancelled := false
	ch.run = &centerTask{status: "Waiting for model", cancel: func() { cancelled = true }}
	ch.started = time.Now()
	ch.draft.SetText("my draft", true)
	a.draw()
	if a.inspectX <= 0 {
		t.Fatal("no inspect button")
	}
	a.click(a.inspectX, 0)
	screen := func() string { return screenText(t, c, 80, 24) }
	if got := screen(); !strings.Contains(got, "live inspection") || !strings.Contains(got, "Waiting for model") || strings.Contains(got, "my draft") {
		t.Fatal(got)
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Name: "shell", Description: "Read fixture", Input: "private command"}, Usage: &harness.Tokens{Input: 125, Window: 8192}}})
	if got := screen(); !strings.Contains(got, "shell · Read fixture") || strings.Contains(got, "private command") || !strings.Contains(got, "125 / 8192") {
		t.Fatal(got)
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{ToolDone: true}})
	if got := screen(); !strings.Contains(got, "Waiting for model") {
		t.Fatal(got)
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "answer"}})
	if got := screen(); !strings.Contains(got, "Writing") {
		t.Fatal(got)
	}
	a.draw()
	a.click(a.inspectX, 0)
	if !ch.editing || ch.inspect != nil || ch.draft.GetText() != "my draft" || cancelled {
		t.Fatal("lost draft or interrupted turn")
	}
	a.draw()
	a.click(a.inspectX, 0)
	if a.input(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0)) || !cancelled || ch.inspect != nil {
		t.Fatal("Ctrl-C did not cancel")
	}
}

// Verifies: S2.7.6.
func TestPartnerBusySlash(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{status: "Writing"}
	ch.started = time.Now()
	for _, name := range []string{"inspect", "usage", "context", "context full", "help"} {
		press(c, "/"+name+"\r")
		if ch.inspect == nil || ch.draft.GetText() != "" || ch.direct.session.Pending() != 0 {
			t.Fatal("not a local inspection", name)
		}
		if name != "inspect" && name != "help" && !strings.Contains(screenText(t, c, 90, 24), "Excludes current work") {
			t.Fatal("snapshot not labeled", name)
		}
		c.handle(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	}
	press(c, "/")
	if ch.menu == nil || !ch.menu.queueMode {
		t.Fatal("missing queue menu")
	}
	before := ch.commands()
	ch.run = nil // Don't change from enqueue to immediate execution under the cursor.
	if !slices.Equal(before, ch.commands()) {
		t.Fatal("choices changed")
	}
	for _, cmd := range before {
		if !duringTurn(cmd.name) && !strings.HasPrefix(cmd.description, "Queue · ") {
			t.Fatal(cmd)
		}
	}
	press(c, "model changed\r")
	if ch.inspect != nil || ch.menu != nil || !slices.Equal(ch.direct.commands, []string{"model changed"}) || ch.direct.session.Pending() != 0 {
		t.Fatal("expected local queue, not immediate change")
	}
	press(c, "/unqueue\r")
	if len(ch.direct.commands) != 0 {
		t.Fatal("could not remove pending command")
	}
	press(c, "queued\r/inspect\r")
	if ch.inspect == nil || !ch.inspect.live || ch.direct.batch.take() != "queued" {
		t.Fatal("lost pending sentence")
	}
}

// Verifies: S2.7.6. An unverifiable build cannot arm a delayed restart.
func TestPartnerBusyUpdate(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{status: "Writing"}
	ch.started = time.Now()
	press(c, "/upda")
	if got := screenText(t, c, 120, 24); !strings.Contains(got, "/update") || !strings.Contains(got, "Queue · restart") {
		t.Fatal(got)
	}
	press(c, "te\r")
	if c.notice == "" || ch.menu != nil || ch.run == nil || ch.direct.restart != nil || ch.direct.session.Pending() != 0 || ch.direct.queuedUpdate != nil || len(ch.direct.commands) > 0 {
		t.Fatal("invalid executable armed an update")
	}
}

// Verifies: S2.7.6. Inspecting activity is read-only and keeps the current
// action visible while the user reads earlier results.
func TestAgentLiveTimeline(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(112, 22)
	c := a.partner
	ch := c.chat
	d := ch.direct
	ch.run = &centerTask{prompt: "private prompt", status: "Waiting for model"}
	ch.started = time.Now().Add(-65 * time.Second)
	ch.draft.SetText("private draft", true)
	d.dock = &signatureView{page: "context", live: true}
	start := func(label string) {
		ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Name: "shell", Description: label, Input: "private command"}}})
	}
	finish := func(code int) {
		ch.updateHarness(harnessEvent{Update: direct.Update{ToolDone: true, ShellExit: &code}})
	}
	for i := 0; i < 26; i++ {
		start(fmt.Sprintf("Check %02d", i))
		finish(0)
	}
	start("Read test results")
	d.activity.active.started = time.Now().Add(-4 * time.Second)
	pane, _ := c.panel(112)
	read := func() string {
		a.draw()
		var b strings.Builder
		for y := 1; y < 22; y++ {
			for x := pane.right; x < pane.right+pane.panelWidth; x++ {
				r, _, _, _ := s.GetContent(x, y)
				b.WriteRune(r)
			}
			b.WriteByte('\n')
		}
		return b.String()
	}
	if got := read(); !strings.Contains(got, "Running tool #27") || !strings.Contains(got, "Read test results") || strings.Contains(got, "private") || len(d.activity.recent) != 24 {
		t.Fatal(got)
	}
	finish(7)
	got := read()
	for _, text := range []string{"Waiting for model", "#27 shell · exit 7 · 4s", "#26 shell · exit 0", "Timeline"} {
		if !strings.Contains(got, text) {
			t.Fatal(text, got)
		}
	}
	a.pointer(tcell.NewEventMouse(pane.right, 8, tcell.WheelDown, 0))
	got = read()
	if d.dock.scroll != 3 || !strings.Contains(got, "↑ Latest") {
		t.Fatal(got)
	}
	start("Another check")
	ch.updateHarness(harnessEvent{Update: direct.Update{ToolDone: true, TimedOut: true}})
	if next := read(); strings.Split(got, "\n")[5] != strings.Split(next, "\n")[5] || d.dock.scroll != 5 {
		t.Fatal("lost reading position", next)
	}
	a.click(pane.right, 20)
	got = read()
	if d.dock.scroll != 0 || !strings.Contains(got, "timed out") || !ch.editing || ch.draft.GetText() != "private draft" {
		t.Fatal(got)
	}
	a.focusPane(sidePane)
	c.motion("Down", 4)
	a.draw()
	c.motion("Home", 0)
	if ch.inspect.scroll != 0 {
		t.Fatal("Home did not return to live activity")
	}
}
