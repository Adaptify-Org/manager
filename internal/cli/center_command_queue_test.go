// Verifies: S2.7.6.
package cli

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestPartnerCommandQueue(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	ch.run = &centerTask{status: "Working"}
	ch.started = time.Now()
	press(c, "/model\r/trace\r/model LAB/Mixed\r")
	if !slices.Equal(d.commands, []string{"model", "trace", "model LAB/Mixed"}) || ch.menu != nil || ch.inspect != nil || ch.draft.GetText() != "" || d.session.Pending() != 0 || len(d.batch.parts) != 0 {
		t.Fatal("not a local FIFO", d.commands)
	}
	if got := screenText(t, c, 120, 24); !strings.Contains(got, "/model → /trace → /model LAB/Mixed") {
		t.Fatal(got)
	}
	press(c, "/unqueue\r")
	if !slices.Equal(d.commands, []string{"model", "trace"}) || !strings.Contains(c.notice, "LAB/Mixed") {
		t.Fatal(d.commands, c.notice)
	}
	press(c, "/inspect\r")
	if ch.inspect == nil || !strings.Contains(ch.inspectPartner(), "/model\n/trace") {
		t.Fatal("live inspection blocked")
	}
	ch.run = nil
	a.runQueuedCommand()
	if len(d.commands) != 2 {
		t.Fatal("replaced inspection")
	}
	press(c, "\x1b")
	if ch.restartReady() == nil {
		t.Fatal("restart could lose commands")
	}
	a.runQueuedCommand()
	if ch.menu == nil || ch.menu.providerIDs == nil || !slices.Equal(d.commands, []string{"trace"}) {
		t.Fatal("model picker did not open", d.commands)
	}
	a.runQueuedCommand()
	if len(d.commands) != 1 {
		t.Fatal("replaced model picker")
	}
	press(c, "\x1b")
	a.runQueuedCommand()
	if len(d.commands) != 0 || c.notice != "no saved session" || d.session.Pending() != 0 {
		t.Fatal("trace not dispatched locally", c.notice)
	}
}

func TestPartnerQueuedCommandBlockers(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	press(c, "send me\r/model\r")
	if a.commandReady() || len(d.commands) != 1 || d.batch.take() != "send me" {
		t.Fatal("grouping")
	}
	d.session.Queue("another message")
	if a.commandReady() || d.session.Next() != "another message" {
		t.Fatal("follow up")
	}
	press(c, "don't lose this")
	a.runQueuedCommand()
	if ch.draft.GetText() != "don't lose this" || len(d.commands) != 1 {
		t.Fatal("draft")
	}
	ch.newDraft()
	a.switchView()
	if a.commandReady() {
		t.Fatal("hidden")
	}
	a.switchView()
	c.pasting = true
	if a.commandReady() {
		t.Fatal("paste")
	}
	c.pasting = false
	a.native = true
	if a.commandReady() {
		t.Fatal("native")
	}
	a.native = false
	a.mouse.down = true
	if a.commandReady() {
		t.Fatal("selection")
	}
	a.mouse.down = false
	if !a.commandReady() {
		t.Fatal("idle command blocked")
	}
	press(c, "/sessions\r")
	if !slices.Equal(d.commands, []string{"model", "sessions"}) {
		t.Fatal("overtook waiting command", d.commands)
	}
	press(c, "/unqueue\r/unqueue\r")
	if len(d.commands) != 0 || a.commandReady() {
		t.Fatal("still queued")
	}
}

func TestPartnerQueuePasteAndCancel(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	press(c, "hello\r")
	c.handle(tcell.NewEventPaste(true))
	press(c, "/model Acme/Mixed")
	c.handle(tcell.NewEventPaste(false))
	if ch.menu == nil || !ch.menu.queueMode || len(d.commands) != 0 || ch.draft.GetText() != "" {
		t.Fatal("paste submitted")
	}
	press(c, "\r/quit\r")
	if !slices.Equal(d.commands, []string{"model Acme/Mixed"}) || ch.menu == nil || len(ch.commands()) != 0 {
		t.Fatal("unexpected command", d.commands)
	}
	c.handle(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0))
	if ch.draft.GetText() != "hello" || len(d.commands) > 0 || d.session.Pending() != 0 {
		t.Fatal("cancel leaked commands into a message")
	}
}

// Verifies: S2.7.6. Typed, pasted and edited /update never reach the worker.
func TestUpdateInputLocal(t *testing.T) {
	for _, busy := range []bool{false, true} {
		for _, kind := range []string{"typed", "pasted", "edited", "menu paste"} {
			a, _ := testApp(t)
			c := a.partner
			ch := c.chat
			d := ch.direct
			if busy {
				ch.run = &centerTask{status: "Working"}
			}
			switch kind {
			case "typed":
				press(c, "/update")
			case "edited":
				ch.draft.SetText("/update", true)
			default:
				text := "/update\r"
				if kind == "menu paste" {
					press(c, "/")
					text = "update"
				}
				c.handle(tcell.NewEventPaste(true))
				press(c, text)
				c.handle(tcell.NewEventPaste(false))
				if ch.menu == nil || ch.menu.query != "update" || c.notice != "" {
					t.Fatal("paste did not wait for Enter", kind)
				}
			}
			press(c, "\r")
			if !strings.Contains(c.notice, "executable") || ch.menu != nil || ch.draft.GetTextLength() != 0 || d.session.Pending() != 0 || len(d.batch.parts) != 0 || len(d.commands) != 0 || d.restart != nil {
				t.Fatalf("%s busy=%v: %q", kind, busy, c.notice)
			}
		}
	}
}

func TestQueuedUpdateSafety(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	arm := func() { d.commands = []string{"update"}; d.queuedUpdate = &partnerBuild{path: "invalid"} }
	arm()
	press(c, "/update\r/trace\r")
	if !slices.Equal(d.commands, []string{"update"}) {
		t.Fatal("duplicate or trailing action", d.commands)
	}
	press(c, "/unqueue\r")
	if d.queuedUpdate != nil || len(d.commands) != 0 {
		t.Fatal("did not cancel")
	}
	arm()
	ch.draft.SetText("keep", true)
	a.runQueuedCommand()
	ch.newDraft()
	a.dock.focus = true
	a.runQueuedCommand()
	a.dock.focus = false
	a.dock.review = &terminalRequest{}
	a.runQueuedCommand()
	a.dock.review = nil
	d.question = &actorQuestion{}
	a.runQueuedCommand()
	d.question = nil
	if len(d.commands) != 1 || d.queuedUpdate == nil {
		t.Fatal("did not wait for idle")
	}
	a.runQueuedCommand()
	if d.restart != nil || d.queuedUpdate != nil || len(d.commands) > 0 || c.notice == "" {
		t.Fatal("did not reject invalid build")
	}
	press(c, "unsent\r")
	arm()
	c.handle(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0))
	if d.queuedUpdate != nil || len(d.commands) != 0 || ch.draft.GetText() != "unsent" {
		t.Fatal("restart survived cancellation")
	}
}
