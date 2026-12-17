package cli

import (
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
	a.input(tcell.NewEventKey(tcell.KeyF3, 0, 0))
	if !ch.editing || ch.inspect != nil || ch.draft.GetText() != "my draft" || cancelled {
		t.Fatal("lost draft or interrupted turn")
	}
	a.input(tcell.NewEventKey(tcell.KeyF3, 0, 0))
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
	if ch.menu == nil || !ch.menu.readOnly {
		t.Fatal("missing read-only menu")
	}
	ch.run = nil // The menu must not grow new operations under the cursor.
	for _, cmd := range ch.commands() {
		if !duringTurn(cmd.name) {
			t.Fatal(cmd.name)
		}
	}
	press(c, "model changed\r")
	if ch.inspect != nil || ch.menu == nil {
		t.Fatal("model switch became available")
	}
	c.handle(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	press(c, "queued\r/inspect\r")
	if ch.inspect == nil || !ch.inspect.live || ch.direct.batch.take() != "queued" {
		t.Fatal("lost pending sentence")
	}
}
