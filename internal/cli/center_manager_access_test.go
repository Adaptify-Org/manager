package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func TestManagerAccessDuringWork(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	d.personal = &direct.PersonalManager{}
	d.ctx = t.Context()
	ch.turns = []chatTurn{{Prompt: "Explore peer discovery\n\nYou (while working): Try a graph", Reply: "private response"}}
	ch.run = &centerTask{prompt: "Change layout", cancel: func() { t.Fatal("stopped worker") }}
	ch.started = time.Now()
	ch.draft.SetText("other unsent draft", true)
	key := func(k tcell.Key) {
		t.Helper()
		if a.input(tcell.NewEventKey(k, 0, 0)) {
			t.Fatal("unexpected quit")
		}
		a.draw()
	}
	s.SetSize(124, 29)
	focusClick(t, a, "personal")
	v := ch.managerView()
	if v == nil || v.attached != "" || len(v.earlier) != 3 {
		t.Fatal("missing separate Manager")
	}
	for _, w := range []int{50, 82, 124} {
		if got := screenText(t, c, w, 29); !strings.Contains(got, "not attached") || !strings.Contains(got, "Explore peer discovery") {
			t.Fatal(got)
		}
	}
	press(c, "Where were we?\r")
	if !strings.Contains(v.review.Text(), "Worker running") || strings.Contains(v.review.Text(), "discovery") {
		t.Fatal(v.review.Text())
	}
	key(tcell.KeyEscape)
	key(tcell.KeyCtrlR)
	key(tcell.KeyCtrlR)
	key(tcell.KeyCtrlR)
	key(tcell.KeyEnter)
	frozen := v.review.Text()
	if !strings.Contains(frozen, "Explore peer discovery") {
		t.Fatal(frozen)
	}
	for _, private := range []string{"other unsent", "private response", "Change layout", "Try a graph"} {
		if strings.Contains(frozen, private) {
			t.Fatal("unselected context leaked")
		}
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{FollowUp: "new direction"}})
	a.input(tcell.NewEventPaste(true))
	press(c, "y")
	a.input(tcell.NewEventPaste(false))
	if v.pending != nil || v.review.Text() != frozen {
		t.Fatal("review was changed or sent")
	}
	key(tcell.KeyEscape)
	key(tcell.KeyEscape)
	if a.focusLabel() != "NORMAL · Manager" {
		t.Fatal(a.focusLabel())
	}
	before := v.draft.GetText()
	paneType(a, "jk")
	focusClick(t, a, "i")
	if !v.writing() || before != "Where were we?" || v.draft.GetText() != before {
		t.Fatal("Manager navigation changed draft")
	}
	key(tcell.KeyEscape)
	key(tcell.KeyEscape)
	if !ch.editing || ch.menu != nil || ch.run == nil || ch.draft.GetText() != "other unsent draft" || d.session.Pending() != 0 {
		t.Fatal("worker was disturbed")
	}
	focusClick(t, a, "personal")
	if ch.managerView() == nil {
		t.Fatal("toolbar not connected")
	}
}
