package cli

import (
	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
	"strings"
	"testing"
	"time"
)

// Verifies: S2.7.6. Never turn ordinary chat text, paste, or a stale click
// into approval of a newly arrived prompt.
func TestPartnerQuestionDialog(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	ch.run = &centerTask{prompt: "ask", cancel: func() {}}
	ch.started = time.Now()
	q := &direct.Clarification{Question: "Keep the old layout?"}
	ch.updateHarness(harnessEvent{Update: direct.Update{Clarify: q}})
	if got := screenText(t, c, 80, 22); !strings.Contains(got, "Assistant question") || !strings.Contains(got, "Enter answer") {
		t.Fatal(got)
	}
	press(c, "yiun")
	if ch.draft.GetText() != "yiun" || d.clarify != q || ch.inspect != nil {
		t.Fatal("stole input")
	}
	focus := func() {
		a.input(tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModCtrl))
		a.draw()
		if ch.inspect == nil || ch.inspect.clarify != q {
			t.Fatal("no focused question")
		}
	}
	focus()
	a.input(tcell.NewEventPaste(true))
	press(c, "yuin\r")
	a.input(tcell.NewEventPaste(false))
	if d.clarify != q || ch.inspect == nil {
		t.Fatal("paste answered")
	}
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if d.clarify != q || ch.inspect != nil || !ch.editing {
		t.Fatal("Enter should defer")
	}
	focus()
	s.SetSize(38, 11)
	a.draw()
	for _, hit := range ch.inspect.hits {
		if hit.x < 0 || hit.x+hit.width > 38 || hit.y >= 11 {
			t.Fatal(hit)
		}
	}
	b := ch.inspect.hits[1]
	a.input(tcell.NewEventMouse(b.x, b.y, tcell.Button1, 0))
	a.input(tcell.NewEventMouse(b.x+1, b.y, tcell.ButtonNone, 0))
	if d.clarify == nil {
		t.Fatal("drag chose answer")
	}
	a.input(tcell.NewEventMouse(b.x, b.y, tcell.Button1, 0))
	a.input(tcell.NewEventMouse(b.x, b.y, tcell.ButtonNone, 0))
	if d.clarify != nil || ch.inspect != nil || ch.draft.GetText() != "yiun" || !ch.editing {
		t.Fatal("lost draft or did not answer")
	}
}

// Verifies: S2.7.6.
func TestPartnerDialogChoice(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{cancel: func() {}}
	ch.started = time.Now()
	ch.direct.signIn = &direct.SignInPause{Status: 401}
	ch.reviewSignIn(true)
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	if a.active != a.partner || ch.inspect.choice != 1 {
		t.Fatal("Tab escaped dialog")
	}
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if ch.inspect != nil || ch.direct.signIn != nil || !ch.editing {
		t.Fatal("focused retry failed")
	}
}

// Verifies: S2.7.6.
func TestReleaseTargets(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	if !validReleaseHash(a) || validReleaseHash(strings.ToUpper(b)) || validReleaseHash("../"+a) || validReleaseHash(a[:12]) {
		t.Fatal("invalid release identifier")
	}
	r := releaseList{releaseIndex: releaseIndex{Builds: []string{a, b, c}}, index: 1}
	for action, want := range map[string]string{"rollback": c, "install": a} {
		if got, err := r.target(action); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	r.index = 0
	if _, err := r.target("install"); err == nil {
		t.Fatal("reinstalled current")
	}
	r.index = 2
	if _, err := r.target("rollback"); err == nil {
		t.Fatal("wrapped to latest")
	}
}
