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
		if !strings.Contains(got, "d Details") || strings.Contains(got, "streamed answer") != (w >= 80) {
			t.Fatalf("width %d: %s", w, got)
		}
	}
	s.SetSize(120, 24)
	a.draw()
	press(c, "hidraft text")
	a.draw()
	if got := screenText(t, c, 120, 24); !strings.Contains(got, "draft text") || !strings.Contains(got, "streamed answer") || !strings.Contains(got, "d Details") {
		t.Fatal(got)
	}
	s.SetSize(60, 22)
	a.draw()
	if !ch.editing || ch.inspect != nil || !strings.Contains(screenText(t, c, 60, 22), "draft text") {
		t.Fatal("write mode should keep the composer visible after resize")
	}
	// When the inspector owns focus it replaces the chat on a narrow screen.
	a.draw()
	a.click(a.inspectX, 0)
	a.draw()
	if ch.editing || ch.inspect == nil {
		t.Fatal("typing into hidden composer")
	}
	a.draw()
	a.click(a.inspectX, 0)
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
	// A failed build check must return directly to the existing draft.
	press(c, "te\r")
	if ch.inspect != nil || ch.menu != nil || ch.direct.restart != nil || !ch.editing || c.notice == "" {
		t.Fatal("failed update left a confirmation or changed chat")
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
	if !ch.editing || ch.inspect != nil || !strings.Contains(screenText(t, c, 120, 26), "d Details") {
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
	a.draw()
	a.click(a.inspectX, 0)
	a.draw()
	if ch.width != original || !ch.editing || ch.inspect != nil {
		t.Fatal("Hide did not hide dock and keep focus")
	}
}

// Verifies: S2.7.6.
func TestPartnerNormalPaneNavigation(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	ch.turns = []chatTurn{{Prompt: "start", Reply: strings.Repeat("long line\n", 70)}}
	a.draw()
	press(a.partner, "\x1bk")
	a.draw()
	if ch.scroll != ch.bottom-1 || ch.direct.follow {
		t.Fatal("k should pause following and move one row")
	}
	press(a.partner, "j")
	a.draw()
	if ch.scroll != ch.bottom || !ch.direct.follow {
		t.Fatal("j should resume at bottom")
	}
	ch.direct.dock = &signatureView{live: true, page: "context"}
	a.draw()
	press(a.partner, "l")
	a.draw()
	if ch.inspect == nil || !ch.inspect.live {
		t.Fatal("l should focus panel")
	}
	pos := ch.scroll
	press(a.partner, "jl")
	a.draw()
	if ch.direct.taskTab != nil || ch.scroll != pos {
		t.Fatal("panel focus moved chat")
	}
	press(a.partner, "h")
	a.draw()
	if ch.inspect != nil || !ch.direct.panelOpen {
		t.Fatal("h should return to chat")
	}
	press(a.partner, "h")
	a.draw()
	if !ch.direct.panelOpen {
		t.Fatal("navigation hid dock")
	}
	press(a.partner, "ihjkl")
	if ch.draft.GetText() != "hjkl" {
		t.Fatal("navigation swallowed draft")
	}
}

// Verifies: S2.7.6. Restoring a tab must never restore the grant, a modal,
// or a full-screen overlay. Narrow windows temporarily suppress the dock.
func TestRestorePartnerPanel(t *testing.T) {
	for _, layout := range []direct.PanelLayout{{}, {Team: true}, {Hidden: true}, {Hidden: true, Team: true}, {Tasks: true}, {Tasks: true, ChatPercent: 35}, {Hidden: true, Tasks: true}} {
		a, s := testApp(t)
		ch := a.partner.chat
		d := ch.direct
		d.restorePanel(layout)
		for _, w := range []int{120, 60, 80, 120} {
			s.SetSize(w, 26)
			a.draw()
			if d.panelLayout() != layout || d.panelOpen != (w >= 80 && !layout.Hidden) || !ch.editing || ch.menu != nil || ch.inspect != nil || d.team != nil || d.link != nil || d.teamView.pending != nil {
				t.Fatalf("width %d layout %+v", w, layout)
			}
			got := screenText(t, a.partner, w, 26)
			if strings.Contains(got, "d Details") != (d.panelOpen && !layout.Team && !layout.Tasks) || strings.Contains(got, "Open tasks") != (d.panelOpen && (layout.Tasks || layout.Team)) {
				t.Fatal(got)
			}
		}
		press(a.partner, "still typing")
		if ch.draft.GetText() != "still typing" {
			t.Fatal("lost focus")
		}
	}
}

// Verifies: S2.7.6. Drawing the slash menu for /update must
// not change the layout passed to the next build.
func TestUpdatePreservesPriorDock(t *testing.T) {
	for _, layout := range []direct.PanelLayout{{Hidden: true}, {}, {Team: true}} {
		a, _ := testApp(t)
		ch := a.partner.chat
		d := ch.direct
		d.restorePanel(layout)
		a.draw()
		press(a.partner, "/upda")
		a.draw()
		if d.dock == nil {
			t.Fatal("menu was not shown in the side pane")
		}
		press(a.partner, "te\r") // no executable in the simulation
		a.draw()
		if d.panelLayout() != layout || !ch.editing || ch.inspect != nil {
			t.Fatalf("update changed %+v to %+v", layout, d.panelLayout())
		}
	}
}

func TestPartnerTasksTab(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	ch.turns = []chatTurn{{Prompt: "work", Reply: "visible response"}}
	ch.draft.SetText("chat draft", true)
	key := func(k tcell.Key) { a.input(tcell.NewEventKey(k, 0, 0)); a.draw() }
	s.SetSize(100, 24)
	a.draw()
	a.click(a.inspectX, 0)
	a.draw()
	p, ok := c.panel(100)
	if !ok {
		t.Fatal("not docked")
	}
	a.click(p.right+10, 1)
	a.draw()
	if ch.menu == nil || ch.menu.tasks == nil {
		t.Fatal("Tasks tab not clickable")
	}
	press(c, "?")
	if got := screenText(t, c, 100, 24); !strings.Contains(got, "private notes") {
		t.Fatal(got)
	}
	press(c, "\x1bnfirst card")
	a.draw()
	p, _ = c.panel(100)
	a.click(p.right, 1)
	a.draw()
	if ch.menu == nil {
		a.click(p.right+10, 1)
		a.draw()
	}
	if ch.menu == nil || ch.menu.tasks.editor != nil || ch.pausedIdea == nil {
		t.Fatal("Board must open in browse mode and keep the note")
	}
	press(c, "i")
	if ch.menu == nil || ch.menu.tasks.editor == nil || ch.menu.tasks.editor.GetText() != "first card" {
		t.Fatal("tab switch discarded editor")
	}
	key(tcell.KeyEnter)
	key(tcell.KeyEscape)
	if ch.menu != nil || !ch.editing || ch.direct.taskTab == nil {
		t.Fatal("no passive panel")
	}
	a.draw()
	a.click(a.inspectX, 0)
	a.draw()
	a.click(a.inspectX, 0)
	a.draw()
	if ch.menu == nil || ch.menu.tasks == nil {
		t.Fatal("reopening forgot task tab")
	}
	if ch.menu.tasks.notes {
		t.Fatal("private notes visible by default")
	}
	press(c, "P")
	key(tcell.KeyEscape)
	press(c, " text")
	for _, width := range []int{80, 102, 150, 60, 115} {
		got := screenText(t, c, width, 23)
		if !strings.Contains(got, "chat draft text") || !strings.Contains(got, "visible response") || strings.Contains(got, "first card") != (width >= 80) {
			t.Fatal(got)
		}
	}
	a.draw()
	p, _ = c.panel(100)
	a.click(p.right, 1)
	if ch.direct.panelTab() != agentTab {
		t.Fatal("Agent not selected")
	}
	a.draw()
	p, _ = c.panel(100)
	a.click(p.right+10, 1)
	a.draw()
	if ch.menu == nil || ch.menu.tasks == nil {
		t.Fatal("Agent to Board")
	}
	p, _ = c.panel(100)
	a.click(p.right, 1)
	a.draw()
	if ch.direct.panelTab() != agentTab || ch.menu != nil {
		t.Fatal("Board to Agent")
	}
	p, _ = c.panel(100)
	a.click(p.right+10, 1)
	a.draw()
	key(tcell.KeyEscape)
	p, _ = c.panel(100)
	a.click(p.right+1, 3)
	if ch.menu == nil || ch.menu.tasks == nil || ch.draft.GetText() != "chat draft text" {
		t.Fatal("lost draft or did not focus task list")
	}
}

func TestBoardSplitCommand(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	s.SetSize(120, 26)
	ch.run = &centerTask{prompt: "current work"}
	ch.started = time.Now()
	press(c, "/board\r")
	a.draw() // A panel docks only after a wide frame has been painted.
	press(c, "\x1b")
	check := func(width, chat, panel int) {
		t.Helper()
		s.SetSize(width, 26)
		a.draw()
		p, ok := c.panel(width)
		if !ok || p.chatWidth != chat || p.panelWidth != panel || ch.width != chat {
			t.Fatalf("width %d: %+v", width, p)
		}
	}
	check(120, 67, 46)
	press(c, "/split 35\r")
	check(120, 40, 73)
	check(80, 38, 35)
	check(207, 70, 130)
	press(c, "/split 5\r")
	check(207, 70, 130)
	if ch.direct.panelLayout().ChatPercent != 35 || len(ch.direct.commands) > 0 || !ch.editing || ch.run == nil {
		t.Fatal("wrong split or interrupted turn")
	}
	press(c, "/split 50%\r")
	check(207, 100, 100)
	press(c, "/split auto\r")
	check(207, 119, 81)
}

func TestPanelTabSwitchKeepsSplit(t *testing.T) {
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	ch.turns = []chatTurn{{Prompt: "work", Reply: strings.Repeat("A long reply that wraps across rows. ", 180)}}
	ch.draft.SetText("preserve this", true)
	mouse := func(x, y int, b tcell.ButtonMask) { a.input(tcell.NewEventMouse(x, y, b, 0)); a.draw() }
	for _, w := range []int{80, 120, 207} {
		s.SetSize(w, 28)
		ch.direct.restorePanel(direct.PanelLayout{})
		a.draw()
		ch.direct.follow = false
		ch.scroll = 5
		check := func() {
			t.Helper()
			before, ok := c.panel(w)
			if !ok {
				t.Fatal("no panel")
			}
			percent := ch.direct.chatPercent
			for _, tab := range []int{boardTab, agentTab, boardTab, agentTab} {
				x := before.right + tab*9 + 1
				mouse(x, 1, tcell.Button1)
				mouse(x, 1, tcell.ButtonNone)
				after, ok := c.panel(w)
				if !ok || after != before || ch.direct.panelTab() != tab || ch.direct.chatPercent != percent || ch.width != before.chatWidth || ch.scroll != 5 || ch.draft.GetText() != "preserve this" {
					t.Fatalf("width %d, tab %d: %+v -> %+v, scroll %d", w, tab, before, after, ch.scroll)
				}
			}
		}
		check()
		p, _ := c.panel(w)
		mouse(p.right-2, 6, tcell.Button1)
		mouse(w/3, 6, tcell.Button1)
		mouse(w/3, 6, tcell.ButtonNone)
		if ch.direct.chatPercent == 0 {
			t.Fatal("drag did not set a split")
		}
		ch.scroll = 5
		check()
	}
}
