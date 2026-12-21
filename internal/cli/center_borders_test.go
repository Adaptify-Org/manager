package cli

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// Verifies: S2.7.6. No width cap, adjacent rails or shell cells under borders.
func TestWorkspaceBorders(t *testing.T) {
	a, p := testTerminal(t)
	s := a.frame.Screen.(tcell.SimulationScreen)
	ch := a.partner.chat
	for _, w := range []int{80, 119, 201, 280} {
		const h = 32
		s.SetSize(w, h)
		ch.direct.dock = nil
		ch.inspect = nil
		ch.menu = nil
		a.draw()
		if ch.width != w-4 {
			t.Fatalf("width %d: chat %d", w, ch.width)
		}
		ch.direct.dock = &signatureView{page: "context", live: true}
		top, _ := a.paneLayout(w, h)
		for _, pane := range []paneID{chatPane, sidePane, shellPane} {
			a.focusPane(pane)
			a.draw()
			panel, ok := a.partner.panel(w)
			if !ok || panel.left != 2 || panel.right+panel.panelWidth != w-2 {
				t.Fatal(w, panel)
			}
			p.mu.Lock()
			cols := p.em.Width()
			p.mu.Unlock()
			if cols != w-4 {
				t.Fatalf("width %d: shell %d", w, cols)
			}
			for _, y := range []int{1, top - 2, top, h - 1} {
				for _, x := range []int{1, w - 2} {
					r, _, st, _ := a.frame.GetContent(x, y)
					_, _, attr := st.Decompose()
					bright := pane == shellPane && y >= top || y < top && (pane == chatPane && x == 1 || pane == sidePane && x == w-2)
					if r != '│' || (attr&tcell.AttrBold != 0) != bright {
						t.Fatal(w, pane, x, y, r, attr)
					}
				}
			}
			for dx := -1; dx <= 1; dx++ {
				r, _, _, _ := a.frame.GetContent(panel.right-2+dx, 4)
				if (r == '│') != (dx == 0) || r == '┃' {
					t.Fatal("double border", dx, r)
				}
			}
			for _, b := range a.dock.buttons {
				if b.start < 2 || b.end > w-2 {
					t.Fatal("button crossed rail", b)
				}
			}
		}
		a.dock.full = true
		a.draw()
		p.mu.Lock()
		cols := p.em.Width()
		p.mu.Unlock()
		if cols != w {
			t.Fatal("maximized shell", cols)
		}
		a.dock.full = false
		a.draw()
	}
	top, _ := a.paneLayout(280, 32)
	a.mouse = pointerState{down: true, x0: 2, y0: top + 1, x1: 277, y1: 31, paneStart: 2, paneEnd: 278}
	if strings.Contains(a.selection(), "│") {
		t.Fatal("border copied into selection")
	}
}
