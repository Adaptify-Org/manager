package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

func TestReadingLongReplies(t *testing.T) {
	text := strings.TrimSpace(strings.Repeat("The first sentence contains 界 and an example. This is another sentence with a few more words. ", 10))
	for _, width := range []int{34, 60, 84, 150, 275} {
		rows := markdownReply(text, width, tcell.StyleDefault)
		gaps := 0
		var words strings.Builder
		for i, row := range rows {
			var b strings.Builder
			for _, run := range row.runs {
				b.WriteString(run.text)
			}
			if uniseg.StringWidth(b.String()) > min(width, proseColumns) {
				t.Fatalf("width %d overflow: %q", width, b.String())
			}
			if b.Len() == 0 {
				if i == 0 || i == len(rows)-1 || !strings.HasSuffix(strings.TrimSpace(words.String()), ".") {
					t.Fatalf("misplaced gap at %d: %s", i, words.String())
				}
				gaps++
			}
			words.WriteString(b.String())
			words.WriteByte(' ')
		}
		if gaps == 0 || strings.Join(strings.Fields(words.String()), " ") != text {
			t.Fatalf("width %d: lost spacing or text: %s", width, words.String())
		}
	}
	code := strings.Repeat("x", 111)
	rows := markdownReply("## Results\n\n- one\n\n- two\n\n```\n"+code+"\n```", 150, tcell.StyleDefault)
	_, _, attr := rows[0].runs[0].style.Decompose()
	if attr&tcell.AttrBold == 0 || attr&tcell.AttrUnderline == 0 || len(rows) != 7 || len(rows[3].runs) != 0 || rows[6].runs[1].text != code {
		t.Fatalf("heading, list spacing or code changed: %+v", rows)
	}
}

func TestReadingDragBothDividers(t *testing.T) {
	a, p := testTerminal(t)
	s := a.frame.Screen.(tcell.SimulationScreen)
	const w, h = 167, 40
	s.SetSize(w, h)
	ch := a.partner.chat
	ch.draft.SetText("preserved", true)
	ch.direct.dock = &signatureView{page: "context", live: true}
	a.draw()
	mouse := func(x, y int, b tcell.ButtonMask) { t.Helper(); a.input(tcell.NewEventMouse(x, y, b, 0)); a.draw() }
	check := func(x, y int, want rune) {
		t.Helper()
		r, _, _, _ := a.frame.GetContent(x, y)
		if r != want {
			t.Fatalf("(%d,%d) got %q want %q", x, y, r, want)
		}
	}
	panel, _ := a.partner.panel(w)
	bar := a.frame.viewHeight
	check(1, bar, '├')
	check(panel.right-2, bar, '┴')
	check(w-2, bar, '┤')
	check(panel.right-2, bar/2, '↔')
	mouse(panel.right-2, bar/2, tcell.Button1)
	mouse(83, bar+2, tcell.Button1)
	if ch.width != 80 || !a.mouse.down || a.mouse.resize != columnDivider {
		t.Fatalf("drag not live: %d", ch.width)
	}
	mouse(83, bar+2, tcell.ButtonNone)
	if ch.direct.panelLayout().ChatPercent != 50 || !a.dock.focus || a.mouse.down {
		t.Fatal("wrong split or changed focus")
	}
	mouse(30, bar, tcell.Button1)
	mouse(120, 15, tcell.Button1)
	check(2, 15, '─')
	mouse(120, 15, tcell.ButtonNone)
	if a.frame.viewHeight != 15 || !a.dock.focus || a.mouse.down || a.dock.dragging || ch.draft.GetText() != "preserved" {
		t.Fatal("horizontal drag changed input state")
	}
	rows, cols, err := pty.Getsize(p.master)
	if err != nil || rows != h-17 || cols != w-4 {
		t.Fatalf("wrong kernel PTY size %dx%d: %v", cols, rows, err)
	}
	a.focusPane(chatPane)
	a.draw()
	mouse(7, 15, tcell.Button1)
	mouse(w-4, 0, tcell.Button1)
	mouse(w-4, 0, tcell.ButtonNone)
	if a.frame.viewHeight != 11 || a.dock.focus || !ch.editing || a.dock.closing {
		t.Fatal("drag crossed into controls")
	}
	mouse(83, 3, tcell.Button1)
	mouse(0, 3, tcell.Button1)
	mouse(0, 3, tcell.ButtonNone)
	if ch.direct.chatPercent != 25 || ch.width != 40 || ch.draft.GetText() != "preserved" {
		t.Fatal("width limits")
	}
	a.dock.collapsed = true
	a.draw()
	if a.frame.viewHeight != h-1 {
		t.Fatal("extra divider in collapsed layout")
	}
	a.dock.collapsed = false
	a.dock.full = true
	a.dock.focus = true
	a.draw()
	if a.frame.viewHeight != 0 {
		t.Fatal("extra divider when maximized")
	}
}

func TestReadingModeBadge(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	ch.draft.SetText("in progress", true)
	for _, width := range []int{38, 100, 191} {
		s.SetSize(width, 21)
		for _, tc := range []struct{ label, action string }{{" WRITE   Esc  Normal", "Esc"}, {" NORMAL   i  Write", "write"}} {
			a.draw()
			var b strings.Builder
			for x := 2; x < width-2; x++ {
				r, _, _, _ := s.GetContent(x, 18)
				b.WriteRune(r)
			}
			if !strings.HasPrefix(b.String(), tc.label) {
				t.Fatalf("%d: %q", width, b.String())
			}
			focusClick(t, a, tc.action)
			if ch.draft.GetText() != "in progress" || ch.editing != (tc.action == "write") {
				t.Fatal("draft or focus changed")
			}
		}
	}
}

func TestReadingPositionDuringDrag(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(167, 30)
	ch := a.partner.chat
	ch.direct.dock = &signatureView{page: "context", live: true}
	var text strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&text, "Sentence%03d has several words to read. ", i)
	}
	ch.turns = []chatTurn{{Prompt: "sample", Reply: text.String()}}
	a.draw()
	ch.direct.follow = false
	ch.scroll = 42
	for len(ch.lines[ch.scroll].runs) == 0 {
		ch.scroll++
	}
	target := strings.Fields(ch.lines[ch.scroll].runs[0].text)[0]
	start := ch.scroll
	panel, _ := a.partner.panel(167)
	x := panel.right - 2
	for _, pos := range []int{x, 85, 74, 60, 55, 50, 45, 71, 83, 91, x} {
		a.input(tcell.NewEventMouse(pos, 7, tcell.Button1, 0))
		a.draw()
		if len(ch.lines[ch.scroll].runs) == 0 || !strings.Contains(ch.lines[ch.scroll].runs[0].text, target) {
			t.Fatalf("passage lost at %d: want %q got %v", pos, target, ch.lines[ch.scroll].runs)
		}
	}
	a.input(tcell.NewEventMouse(x, 7, tcell.ButtonNone, 0))
	a.draw()
	if ch.scroll != start {
		t.Fatalf("drift: %d to %d", start, ch.scroll)
	}
}

// Verifies: S2.7.6. Style changes do not hide prose boundaries. A long
// sentence can rest at a word, but source line breaks are not double spaced.
func TestReadingDenseStyledProse(t *testing.T) {
	for _, width := range []int{34, 54, 112} {
		for _, prefix := range []string{"", "- ", "> "} {
			raw := strings.TrimSpace(strings.Repeat("**Reading** the `source` carefully makes it easier to follow a complicated example. ", 6))
			rows := markdownReply(prefix+raw, width, tcell.StyleDefault)
			var words []string
			gaps := 0
			for _, l := range rows {
				var b strings.Builder
				for _, r := range l.runs {
					b.WriteString(r.text)
				}
				if uniseg.StringWidth(b.String()) > min(width, 68) {
					t.Fatal("prose too wide", b.String())
				}
				if b.Len() == 0 {
					gaps++
				}
				words = append(words, strings.Fields(strings.TrimLeft(b.String(), "•│ "))...)
			}
			if gaps < 2 || strings.Join(words, " ") != strings.NewReplacer("**", "", "`", "").Replace(raw) {
				t.Fatal("missing spacing or words", prefix, width, gaps, words)
			}
		}
		raw := strings.TrimSpace(strings.Repeat("one very long sentence without a convenient pause ", 18))
		rows := markdownReply(raw, width, tcell.StyleDefault)
		dense := 0
		var words []string
		for _, l := range rows {
			if len(l.runs) == 0 {
				dense = 0
				continue
			}
			dense++
			if dense > 5 {
				t.Fatal("dense block", width, dense)
			}
			for _, r := range l.runs {
				words = append(words, strings.Fields(r.text)...)
			}
		}
		if strings.Join(words, " ") != raw {
			t.Fatal("word was split or lost")
		}
		if rows := markdownReply(strings.Repeat("short line\n", 12), width, tcell.StyleDefault); len(rows) != 12 {
			t.Fatalf("explicit rows changed: %d", len(rows))
		}
	}
}

func TestReadingShortFinalLine(t *testing.T) {
	rows := markdownReply("**Reading** the `source` carefully makes it easier to follow a complicated example.", 110, tcell.StyleDefault)
	if len(rows) != 2 || len(strings.Fields(rows[1].runs[0].text)) < 2 {
		t.Fatalf("orphaned word: %+v", rows)
	}
}
