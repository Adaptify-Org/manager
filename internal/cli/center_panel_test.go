package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

// Verifies: S2.7.6.
func TestPartnerSidePanel(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{prompt: "current request", status: "Waiting for model"}
	ch.started = time.Now()
	press(c, "/inspect\r")
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "streamed answer"}})
	for _, w := range []int{80, 96, 180, 79, 38, 120} {
		got := screenText(t, c, w, 24)
		if !strings.Contains(got, "live inspection") || strings.Contains(got, "streamed answer") != (w >= 80) {
			t.Fatalf("width %d: %s", w, got)
		}
	}
	s.SetSize(120, 24)
	a.draw()
	press(c, "idraft text")
	a.draw()
	if got := screenText(t, c, 120, 24); !strings.Contains(got, "draft text") || !strings.Contains(got, "streamed answer") || !strings.Contains(got, "live inspection") {
		t.Fatal(got)
	}
	s.SetSize(60, 22)
	a.draw()
	if ch.editing {
		t.Fatal("typing into hidden composer")
	}
	a.input(tcell.NewEventKey(tcell.KeyF3, 0, 0))
	if ch.draft.GetText() != "draft text" || ch.inspect != nil || !ch.editing {
		t.Fatal("draft lost on resize")
	}
}

// Verifies: S2.7.6.
func TestPartnerPanelMouse(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	ch.turns = []chatTurn{{Prompt: "question", Reply: strings.Repeat("chat row\n", 40)}}
	press(c, "/help\r")
	a.draw()
	p, ok := c.panel(80)
	if !ok {
		t.Fatal("no side panel")
	}
	pos := ch.scroll
	a.pointer(tcell.NewEventMouse(p.right, 5, tcell.WheelDown, 0))
	a.draw()
	if ch.inspect.scroll == 0 || ch.scroll != pos {
		t.Fatal("panel wheel moved chat")
	}
	right := ch.inspect.scroll
	a.pointer(tcell.NewEventMouse(p.left, 5, tcell.WheelUp, 0))
	a.draw()
	if ch.inspect.scroll != right || ch.scroll >= pos || ch.direct.follow {
		t.Fatal("chat wheel moved panel")
	}
	a.pointer(tcell.NewEventMouse(p.left, 4, tcell.Button1, 0))
	a.pointer(tcell.NewEventMouse(p.left+7, 6, tcell.ButtonNone, 0))
	if got := string(s.GetClipboardData()); got != "chat row\nchat row\nchat row" {
		t.Fatalf("cross-pane copy: %q", got)
	}
	a.feedback = ""
	press(c, "q/")
	a.draw()
	a.click(p.left, 5)
	if ch.menu.index != 0 {
		t.Fatal("chat click selected menu item")
	}
	a.click(p.right, 5)
	if ch.menu.index != 2 {
		t.Fatal("panel click did not select item")
	}
}

// Verifies: S2.7.6.
func TestPartnerUpdateBesideChat(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.turns = []chatTurn{{Prompt: "question", Reply: "last response"}}
	press(c, "/upda")
	if got := screenText(t, c, 100, 24); !strings.Contains(got, "last response") || !strings.Contains(got, "/update") {
		t.Fatal(got)
	}
	ch.menu = nil
	ch.inspect = &signatureView{page: "context", update: &partnerBuild{}, wasEditing: true}
	ch.direct.inspection = "Restart this session?"
	if got := screenText(t, c, 100, 24); !strings.Contains(got, "last response") || !strings.Contains(got, "Restart this session?") {
		t.Fatal(got)
	}
	press(c, "in")
	if ch.inspect != nil || ch.draft.GetText() != "" || ch.direct.restart != nil || !ch.editing {
		t.Fatal("confirmation bypassed or chat changed")
	}
}

// Verifies: S2.7.6. A command changes the contents of the dock, not the
// dimensions of the transcript or its scroll position.
func TestPartnerDockStaysPut(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(120, 26)
	c := a.partner
	ch := c.chat
	ch.turns = []chatTurn{{Prompt: "work", Reply: strings.Repeat("a long running conversation\n", 50)}}
	a.draw()
	original := ch.width
	press(c, "/")
	a.draw()
	width, bottom := ch.width, ch.bottom
	if width >= original {
		t.Fatal("command pane did not open")
	}
	check := func(stage string) {
		t.Helper()
		a.draw()
		if ch.width != width || ch.bottom != bottom || ch.scroll != bottom {
			t.Fatalf("%s shifted chat: width %d -> %d, bottom %d -> %d, scroll %d", stage, width, ch.width, bottom, ch.bottom, ch.scroll)
		}
	}
	esc := func() { a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0)) }
	press(c, "help\r")
	check("help")
	esc()
	check("back to chat")
	if !ch.editing || ch.inspect != nil || !strings.Contains(screenText(t, c, 120, 26), "live inspection") {
		t.Fatal("live status did not stay docked")
	}
	press(c, "/")
	check("open commands")
	esc()
	check("cancel commands")
	press(c, "/inspect\r")
	check("inspect")
	esc()
	check("dismiss inspection")
	press(c, "draft")
	check("type")
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	a.draw()
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	check("return from dashboard")
	if ch.draft.GetText() != "draft" {
		t.Fatal("draft lost")
	}
	a.input(tcell.NewEventKey(tcell.KeyF3, 0, 0))
	a.draw()
	if ch.width != original || !ch.editing || ch.inspect != nil {
		t.Fatal("F3 did not hide dock and keep focus")
	}
}
