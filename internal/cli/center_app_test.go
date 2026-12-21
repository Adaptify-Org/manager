package cli

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"manager/internal/direct"
)

// Verifies: S2.7.6.
func TestPartnerShortcuts(t *testing.T) {
	for _, test := range []struct {
		args  []string
		want  bool
		flags []string
	}{
		{nil, false, nil}, {[]string{"tasks"}, false, nil}, {[]string{"tui"}, true, nil},
		{[]string{"--resume", "abc"}, true, []string{"--resume", "abc"}},
		{[]string{"tui", "--chat-only"}, true, []string{"--chat-only"}},
		{[]string{"-c"}, true, []string{"-c"}}, {[]string{"--model=fixture"}, true, []string{"--model=fixture"}},
		{[]string{"--chatgpt", "-c"}, true, []string{"--chatgpt", "-c"}},
		{[]string{"-p", "team", "tui", "actor"}, false, nil}, {[]string{"tui", "-p", "team", "actor"}, false, nil},
		{[]string{"tui", "-p=team", "actor"}, false, nil},
		{[]string{"tui", "actor", "project", "id"}, false, nil}, {[]string{"center"}, false, nil}, {[]string{"--version"}, false, nil},
	} {
		flags, ok := partnerArgs(test.args)
		if ok != test.want || !slices.Equal(flags, test.flags) {
			t.Errorf("%q: %v %q", test.args, ok, flags)
		}
	}
}

func testApp(t *testing.T) (*terminalApp, tcell.SimulationScreen) {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	s.SetSize(80, 22)
	d := &harnessView{session: &direct.Chat{Model: "fixture", Mode: "Chat only"}, follow: true}
	ch := &centerChat{key: chatKey{actor: "fixture"}, direct: d, editing: true}
	ch.newDraft()
	partner := &center{chat: ch}
	a := &terminalApp{partner: partner, active: partner, dashboard: &center{integrated: true, rows: []centerRow{{id: "one", title: "One"}, {id: "two", title: "Two"}}}, loaded: true}
	a.frame.Screen = s
	return a, s
}

// Verifies: S2.7.6, S2.7.2.
func TestPartnerSwitchWhileStreaming(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	ch.turns = []chatTurn{{Prompt: "first", Reply: strings.Repeat("long line\n", 50)}}
	ch.run = &centerTask{prompt: "next"}
	ch.started = time.Now()
	// Start with a visible model label so the background update adds only text.
	ch.updateHarness(harnessEvent{Update: direct.Update{Activity: "Reading"}})
	ch.draft.SetText("unsubmitted", true)
	a.draw()
	first := &ch.historyLines[0]
	if ch.scroll == 0 {
		t.Fatal("expected long history")
	}
	a.input(tcell.NewEventMouse(5, 5, tcell.WheelUp, 0))
	a.draw()
	pos := ch.scroll
	if pos >= ch.bottom || ch.direct.follow {
		t.Fatal("wheel did not pause following")
	}
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	a.draw()
	if a.active != a.dashboard {
		t.Fatal("cannot open dashboard")
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "additional\nresponse"}})
	a.input(tcell.NewEventMouse(4, 6, tcell.Button1, 0))
	a.input(tcell.NewEventMouse(4, 6, tcell.ButtonNone, 0))
	if !a.dashboard.detail || a.dashboard.cursor != 1 {
		t.Fatal("wrong detail")
	}
	a.input(tcell.NewEventMouse(5, 0, tcell.Button1, 0))
	a.input(tcell.NewEventMouse(5, 0, tcell.ButtonNone, 0))
	a.draw()
	if a.active != a.partner || ch.scroll != pos || ch.draft.GetText() != "unsubmitted" || ch.run == nil || &ch.historyLines[0] != first {
		t.Fatal("lost position, draft, running turn or layout cache")
	}
	// Two lines arrived in the background, so the first wheel step is no longer enough.
	a.input(tcell.NewEventMouse(5, 5, tcell.WheelDown, 0))
	a.draw()
	if ch.direct.follow {
		t.Fatal("jumped past unread content")
	}
	a.input(tcell.NewEventMouse(5, 5, tcell.WheelDown, 0))
	a.draw()
	if ch.scroll != ch.bottom || !ch.direct.follow {
		t.Fatal("did not resume following at bottom")
	}
	ch.draft.SetText("@path", true)
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	if a.active != a.partner || a.partner.notice != "No matching paths" {
		t.Fatal("Tab hijacked path completion")
	}
	a.input(tcell.NewEventPaste(true))
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	a.input(tcell.NewEventPaste(false))
	if a.active != a.partner || !strings.Contains(ch.draft.GetText(), "\t") {
		t.Fatal("paste switched views")
	}
}

// Verifies: S2.7.6.
func TestMouseCopiesVisibleCellsAndFullReply(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	ch.turns = []chatTurn{{Prompt: "go", Reply: "**你好**\nCafe\u0301"}}
	ch.draft.SetText("words", true)
	a.draw()
	drag := func(x0, y0, x1, y1 int) {
		t.Helper()
		a.input(tcell.NewEventMouse(x0, y0, tcell.Button1, 0))
		a.input(tcell.NewEventMouse(x1, y1, tcell.Button1, 0))
		a.draw()
		a.input(tcell.NewEventMouse(x1, y1, tcell.ButtonNone, 0))
		a.feedback = ""
		a.draw()
	}
	drag(5, 8, 2, 7)
	if got := string(s.GetClipboardData()); got != "你好\nCafe\u0301" {
		t.Fatalf("selection %q", got)
	}
	drag(70, 0, 70, 0)
	if got := string(s.GetClipboardData()); got != ch.turns[0].Reply {
		t.Fatalf("whole reply %q", got)
	}
	drag(4, 16, 7, 16)
	if got := string(s.GetClipboardData()); got != "wor" {
		t.Fatalf("composer %q", got)
	}
	s.SetSize(116, 22)
	focusClick(t, a, "nativeCopy")
	drag(2, 7, 5, 7)
	a.input(tcell.NewEventPaste(true))
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	a.input(tcell.NewEventKey(tcell.KeyTab, 0, 0))
	a.input(tcell.NewEventPaste(false))
	if !a.native || a.active != a.partner || string(s.GetClipboardData()) != "wor" {
		t.Fatal("captured mouse in native mode")
	}
}

func TestNoManagerFunctionKeys(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(126, 30)
	ch := a.partner.chat
	ch.draft.SetText("preserved", true)
	check := func() {
		t.Helper()
		a.draw()
		owner := a.partner.inputOwner()
		focus := a.focusLabel()
		tab := ch.direct.taskTab
		dock := ch.direct.dock
		for k := tcell.KeyF1; k <= tcell.KeyF64; k++ {
			if a.input(tcell.NewEventKey(k, 0, 0)) || a.active != a.partner || a.native || a.focusLabel() != focus || a.partner.inputOwner() != owner || ch.direct.taskTab != tab || ch.direct.dock != dock || ch.draft.GetText() != "preserved" {
				t.Fatalf("unexpected action on %v in %s", k, focus)
			}
		}
	}
	check()
	a.click(a.boardX, 0)
	check()
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	check()
	focusClick(t, a, "showNotes")
	if ch.menu == nil || !ch.menu.tasks.notes || ch.menu.tasks.editor != nil {
		t.Fatal("opening notes started a new note")
	}
	paneType(a, "n")
	if ch.menu == nil || ch.menu.tasks.editor == nil {
		t.Fatal("new idea did not open")
	}
	check()
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	paneType(a, "?")
	if ch.menu.tasks.review == "" {
		t.Fatal("no review")
	}
	check()
}
func TestSelectionAndHideCommands(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	a.draw()
	paneType(a, "/select\r")
	if !a.native || ch.direct.dock != nil {
		t.Fatal("select did not freeze chat")
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	if a.native {
		t.Fatal("native mode still active")
	}
	paneType(a, "/inspect\r")
	a.draw()
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	a.draw()
	if ch.direct.dock == nil {
		t.Fatal("missing panel")
	}
	paneType(a, "/hide\r")
	a.draw()
	if ch.direct.dock != nil || ch.direct.panelOpen {
		t.Fatal("panel still open")
	}
}
