package cli

import (
	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
	"strings"
	"testing"
	"time"
)

func focusClick(t *testing.T, a *terminalApp, name string) {
	t.Helper()
	a.draw()
	for _, b := range a.active.controls {
		if b.action == name {
			for _, button := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
				if a.input(tcell.NewEventMouse(b.x, b.y, button, 0)) {
					t.Fatal("exited on", name)
				}
			}
			a.draw()
			return
		}
	}
	t.Fatal("no control", name, a.focusLabel())
}

func TestFocusNavigation(t *testing.T) {
	for _, width := range []int{38, 60, 80, 105, 170} {
		a, s := testApp(t)
		s.SetSize(width, 25)
		c := a.partner
		ch := c.chat
		ch.turns = []chatTurn{{Prompt: "start", Reply: strings.Repeat("sample line\n", 70)}}
		key := func(k tcell.Key) { a.input(tcell.NewEventKey(k, 0, 0)); a.draw() }
		check := func(want string) {
			t.Helper()
			a.draw()
			if got := a.focusLabel(); got != want {
				t.Fatalf("width %d: want %s, got %s", width, want, got)
			}
			var row strings.Builder
			for x := 0; x < width; x++ {
				r, _, _, _ := s.GetContent(x, 0)
				row.WriteRune(r)
			}
			if !strings.Contains(row.String(), want) {
				t.Fatalf("focus missing: %q", row.String())
			}
		}
		press(c, "draft")
		check("WRITE · Chat")
		key(tcell.KeyEscape)
		check("NORMAL · Chat")
		key(tcell.KeyUp)
		if ch.scroll != ch.bottom-1 {
			t.Fatal("scroll")
		}
		key(tcell.KeyDown)
		key(tcell.KeyRight)
		check("NORMAL · Chat")
		if width >= 80 {
			ch.direct.dock = &signatureView{live: true, page: "context"}
			a.draw()
			key(tcell.KeyRight)
			check("NORMAL · Agent")
			key(tcell.KeyRight)
			check("NORMAL · Agent")
			key(tcell.KeyLeft)
			check("NORMAL · Chat")
		}
		press(c, "/board\r")
		check("NORMAL · Board")
		key(tcell.KeyRight)
		check("NORMAL · Board")
		press(c, "i")
		check("WRITE · Board")
		key(tcell.KeyEscape)
		check("NORMAL · Board")
		press(c, "hi")
		check("WRITE · Chat")
		press(c, "hjkl")
		if ch.draft.GetText() != "drafthjkl" {
			t.Fatal("draft lost")
		}
		key(tcell.KeyEscape)
		press(c, "ll")
		if width >= 80 {
			check("NORMAL · Board")
		} else {
			check("NORMAL · Chat")
		}
		press(c, "i")
		if width >= 80 {
			check("WRITE · Board")
		} else {
			check("WRITE · Chat")
		}
	}
}
func TestFocusMouseControls(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	ch.draft.SetText("draft", true)
	focusClick(t, a, "commands")
	if ch.menu == nil {
		t.Fatal("no commands")
	}
	focusClick(t, a, "Down")
	if ch.menu.index != 1 {
		t.Fatal("wrong selection")
	}
	focusClick(t, a, "Enter")
	if a.focusLabel() != "NORMAL · Board" {
		t.Fatal(a.focusLabel())
	}
	focusClick(t, a, "n")
	press(a.partner, "hjkl")
	if a.focusLabel() != "WRITE · Board" {
		t.Fatal(a.focusLabel())
	}
	focusClick(t, a, "Enter")
	if len(ch.direct.taskTab.rows) != 1 {
		t.Fatal("no saved idea")
	}
	focusClick(t, a, "write")
	if !ch.editing || ch.draft.GetText() != "draft" {
		t.Fatal("lost draft")
	}
	focusClick(t, a, "Esc")
	focusClick(t, a, "pick")
	a.input(tcell.NewEventKey(tcell.KeyRight, 0, 0))
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	focusClick(t, a, "chat")
	if ch.editing || ch.menu != nil || ch.inspect != nil {
		t.Fatal("wrong focus")
	}
	focusClick(t, a, "write")
	focusClick(t, a, "Enter")
	defer ch.direct.batch.take()
	if len(ch.direct.batch.parts) != 1 {
		t.Fatal("did not stage")
	}
	focusClick(t, a, "Up")
	if ch.draft.GetText() != "draft" {
		t.Fatal("did not recall")
	}
}
func TestFocusReview(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	ch.run = &centerTask{cancel: func() {}}
	ch.started = time.Now()
	d := ch.direct
	d.clarify = &direct.Clarification{Question: "Which?"}
	a.draw()
	enter := tcell.NewEventKey(tcell.KeyEnter, 0, 0)
	a.input(enter)
	if ch.inspect == nil || ch.inspect.clarify == nil {
		t.Fatal("preview not focused")
	}
	a.input(enter)
	if ch.inspect != nil || d.clarify == nil {
		t.Fatal("Enter approved")
	}
	press(a.partner, "keep")
	focusClick(t, a, "review:answer")
	if ch.inspect == nil || d.clarify == nil {
		t.Fatal("review not opened")
	}
	press(a.partner, "\x1b\x1b\r")
	if ch.inspect == nil || ch.draft.GetText() != "keep" || d.clarify == nil {
		t.Fatal("Esc Enter did not preserve draft")
	}
}
func TestWorkspaceRoundTrip(t *testing.T) {
	a, _ := testTerminal(t)
	a.dock.focus = false
	c := a.partner
	ch := c.chat
	ch.draft.SetText("preserved", true)
	c.openTasks()
	a.draw()
	board := ch.direct.taskTab
	alt := func(k tcell.Key) { a.input(tcell.NewEventKey(k, 0, tcell.ModAlt)); a.draw() }
	alt(tcell.KeyDown)
	if !a.dock.focus {
		t.Fatal("no shell focus")
	}
	alt(tcell.KeyUp)
	if a.pane() != sidePane || ch.menu.tasks != board {
		t.Fatal("wrong return pane")
	}
	alt(tcell.KeyLeft)
	if ch.draft.GetText() != "preserved" || a.pane() != chatPane {
		t.Fatal("lost draft")
	}
	c.selectPanel(agentTab)
	a.draw()
	v := ch.inspect
	v.scroll = 2
	a.focusPane(shellPane)
	a.focusPane(sidePane)
	if ch.inspect != v || ch.inspect.scroll != 2 {
		t.Fatal("shell return replaced inspector")
	}

}

func TestWorkspaceReviewReturn(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.draft.SetText("preserved", true)
	ch.run = &centerTask{prompt: "ask", cancel: func() {}}
	ch.started = time.Now()
	c.openTasks()
	press(c, "nfirst\rnsecond\rj")
	menu := ch.menu
	index := menu.tasks.index
	ch.direct.clarify = &direct.Clarification{Question: "Proceed?"}
	focusClick(t, a, "focusReview")
	press(c, "n")
	if ch.menu != menu || menu.tasks.index != index || ch.draft.GetText() != "preserved" || ch.direct.clarify != nil {
		t.Fatal("answer lost board state")
	}
	c.selectPanel(agentTab)
	a.draw()
	v := ch.inspect
	ch.direct.clarify = &direct.Clarification{Question: "Again?"}
	focusClick(t, a, "focusReview")
	press(c, "\x1b")
	if ch.inspect != v || ch.direct.clarify == nil || ch.editing {
		t.Fatal("defer lost agent state")
	}
}

// Verifies: S2.7.6.
func TestWriteModeSingleKeyAndWindow(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	a, s := testApp(t)
	ch := a.partner.chat
	ch.draft.SetText("draft", true)
	key := func(k tcell.Key, r rune, m tcell.ModMask) { a.input(tcell.NewEventKey(k, r, m)); a.draw() }
	check := func(write bool) {
		t.Helper()
		if ch.editing != write || ch.draft.GetText() != "draft" {
			t.Fatalf("mode %v draft %q", ch.editing, ch.draft.GetText())
		}
		for _, pos := range [][2]int{{0, 0}, {79, 21}, {44, 10}} {
			_, _, st, _ := s.GetContent(pos[0], pos[1])
			_, bg, _ := st.Decompose()
			if bg != tcell.ColorDefault {
				t.Fatalf("wrong background at %v: %v", pos, bg)
			}
		}
		want := tcell.ColorAqua
		if write {
			want = tcell.ColorLime
		}
		_, _, rail, _ := s.GetContent(1, 4)
		fg, _, _ := rail.Decompose()
		_, _, badge, _ := s.GetContent(3, 19)
		_, bg, _ := badge.Decompose()
		if fg != want || bg != want {
			t.Fatalf("rail %v badge %v want %v", fg, bg, want)
		}
		for _, y := range []int{15, 19} {
			r, _, st, _ := s.GetContent(30, y)
			fg, bg, _ := st.Decompose()
			if write && (r != '─' || fg != want || bg != tcell.ColorDefault) || !write && r == '─' {
				t.Fatalf("composer at %d: %c %v %v", y, r, fg, bg)
			}
		}
	}
	a.draw()
	check(true)
	for _, prefix := range []rune{'g', ' ', '3'} {
		key(tcell.KeyEscape, 0, 0)
		check(false)
		key(tcell.KeyRune, prefix, 0)
		key(tcell.KeyRune, 'i', 0)
		check(true)
	}
	key(tcell.KeyRune, 'i', tcell.ModAlt)
	check(true)
	key(tcell.KeyRune, 'i', 0)
	if ch.draft.GetText() != "drafti" {
		t.Fatal("literal i lost")
	}
	t.Setenv("NO_COLOR", "1")
	a.draw()
	_, _, st, _ := s.GetContent(30, 15)
	fg, bg, _ := st.Decompose()
	if fg != tcell.ColorDefault || bg != tcell.ColorDefault {
		t.Fatal("NO_COLOR ignored")
	}
}

// Verifies: S2.7.6. A short chat can share the top rule with the handle.
func TestWriteOutlineSplit(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	ch.direct.dock = &signatureView{page: "context", live: true}
	ch.draft.SetText("preserved", true)
	for _, height := range []int{11, 14, 15, 22} {
		s.SetSize(96, height)
		a.draw()
		panel, _ := a.partner.panel(96)
		if r, _, _, _ := s.GetContent(panel.right-2, height/2); r != '↔' {
			t.Fatal("handle covered", height)
		}
		x, y, _, _ := ch.draft.GetRect()
		if r, _, _, _ := s.GetContent(x, y); r != 'p' {
			t.Fatal("draft covered", height)
		}
		if r, _, _, _ := s.GetContent(panel.right-2, height-3); r != '┤' {
			t.Fatal("composer rule crossed divider", height)
		}
	}
}
