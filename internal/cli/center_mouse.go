package cli

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type pointerState struct {
	paneStart, paneEnd int // clamp a multiline drag to its starting pane
	down               bool
	draft              *tview.TextArea
	x0, y0, x1, y1     int
}

func (m pointerState) bounds() (int, int, int, int) {
	if m.y0 > m.y1 || m.y0 == m.y1 && m.x0 > m.x1 {
		return m.x1, m.y1, m.x0, m.y0
	}
	return m.x0, m.y0, m.x1, m.y1
}
func (m pointerState) selected(x, y, width int) bool {
	if !m.down || m.draft != nil || m.x0 == m.x1 && m.y0 == m.y1 {
		return false
	}
	if m.paneEnd > 0 && (x < m.paneStart || x >= m.paneEnd) {
		return false
	}
	left, top, right, bottom := m.bounds()
	return y >= top && y <= bottom && (y > top || x+width > left) && (y < bottom || x <= right)
}

// Read visible graphemes, not raw provider data or terminal escape sequences.
func (a *terminalApp) selection() string {
	w, h := a.frame.cells.Size()
	_, top, _, bottom := a.mouse.bounds()
	var rows []string
	for y := max(0, top); y <= min(h-1, bottom); y++ {
		var b strings.Builder
		for x := 0; x < w; {
			r, comb, _, width := a.frame.GetContent(x, y)
			if a.mouse.selected(x, y, width) {
				b.WriteRune(r)
				b.WriteString(string(comb))
			}
			x += width
		}
		row := strings.TrimRight(b.String(), " ")
		if y > top && a.mouse.paneEnd == 0 {
			row = strings.TrimPrefix(row, strings.Repeat(" ", max(0, (w-min(w-4, 108))/2)))
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}

func (a *terminalApp) copyText(text string) {
	// Never pass terminal control characters from a reply to the clipboard.
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	if strings.TrimSpace(text) == "" {
		return
	}
	a.until = time.Now().Add(1500 * time.Millisecond)
	if _, sim := a.frame.Screen.(tcell.SimulationScreen); !sim && runtime.GOOS == "darwin" && os.Getenv("SSH_TTY") == "" && os.Getenv("SSH_CONNECTION") == "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
		cmd.Env = []string{"LANG=en_US.UTF-8"}
		cmd.Stdin = strings.NewReader(text)
		if cmd.Run() == nil {
			a.feedback = "Copied"
			return
		}
	}
	a.frame.SetClipboard([]byte(text))
	a.feedback = "Copy sent · F2 for native selection"
}

func (a *terminalApp) pointer(ev *tcell.EventMouse) {
	x, y := ev.Position()
	m := &a.mouse
	c := a.active
	ch := c.chat
	switch ev.Buttons() {
	case tcell.WheelDown, tcell.WheelUp:
		if m.down || c.confirm || c.editor != nil {
			return
		}
		key := tcell.KeyDown
		if ev.Buttons() == tcell.WheelUp {
			key = tcell.KeyUp
		}
		w, _ := a.frame.Size()
		if p, ok := c.panel(w); ok {
			delta := 3
			if key == tcell.KeyUp {
				delta = -3
			}
			if x < p.right-2 {
				ch.scroll = min(ch.bottom, max(0, ch.scroll+delta))
				ch.direct.follow = ch.scroll == ch.bottom
				return
			}
			if ch.inspect == nil && ch.menu == nil && ch.direct.dock != nil {
				ch.direct.dock.scroll = max(0, ch.direct.dock.scroll+delta)
				return
			}
		}
		if ch != nil && ch.menu != nil {
			c.menuKey(tcell.NewEventKey(key, 0, 0))
			return
		}
		step := 1
		if ch != nil || c.detail || c.task != nil || c.help {
			step = 3
		}
		c.motion(tcell.NewEventKey(key, 0, 0).Name(), step)
	case tcell.Button1:
		action := tview.MouseMove
		if !m.down {
			*m = pointerState{down: true, x0: x, y0: y}
			w, _ := a.frame.Size()
			if p, ok := c.panel(w); ok && y > 0 {
				if x < p.right-2 {
					m.paneStart, m.paneEnd = p.left, p.left+p.chatWidth
				} else {
					m.paneStart, m.paneEnd = p.right, p.right+p.panelWidth
				}
			}
			if ch != nil && ch.editing && ch.menu == nil && (ch.inspect == nil || ch.inspect.live) && ch.diff == nil && ch.draft.InRect(x, y) {
				m.draft = ch.draft
				action = tview.MouseLeftDown
			}
		}
		m.x1, m.y1 = x, y
		if m.draft != nil {
			m.draft.MouseHandler()(action, ev, func(tview.Primitive) {})
		}
	case tcell.ButtonNone:
		if !m.down {
			return
		}
		defer func() { *m = pointerState{} }()
		m.x1, m.y1 = x, y
		if m.draft != nil {
			m.draft.MouseHandler()(tview.MouseLeftUp, ev, func(tview.Primitive) {})
			if text, start, end := m.draft.GetSelection(); start != end {
				a.copyText(text)
			}
		} else if x != m.x0 || y != m.y0 {
			a.copyText(a.selection())
		} else {
			a.click(x, y)
		}
	}
}

func (a *terminalApp) click(x, y int) {
	c := a.active
	w, h := a.frame.Size()
	left, width := c.contentBounds(w)
	if x < left || x >= left+width {
		return
	}
	if y == 0 {
		if a.feedback != "" {
			return
		}
		if x < a.navEnd {
			if a.partner != nil {
				a.switchView()
			} else {
				c.handle(tcell.NewEventKey(tcell.KeyRune, 'p', 0))
			}
		} else if c == a.partner && a.inspectX > 0 && x >= a.inspectX && x < a.inspectX+10 && c.chat.menu == nil {
			c.chat.toggleInspector()
		} else if a.copyX >= 0 && x >= a.copyX && a.canCopy() {
			turns := c.chat.turns
			a.copyText(turns[len(turns)-1].Reply)
		}
		return
	}
	if ch := c.chat; ch != nil {
		if p, ok := c.panel(w); ok && x < p.right {
			if ch.inspect != nil && ch.inspect.live && y == h-2 {
				ch.editing = true
			}
			return
		}
		if menu := ch.menu; menu != nil && y >= 3 && y < h-3 {
			n := len(ch.commands())
			if menu.models != nil {
				n = len(menu.matchingModels())
			}
			target := max(0, menu.index-c.pageSize+1) + y - 3
			if target < n {
				menu.index = target
			}
		} else if y == h-2 && ch.menu == nil && ch.inspect == nil && ch.diff == nil && !ch.editing && !ch.reset && (ch.run == nil || ch.direct != nil) {
			ch.editing = true
		}
		return
	}
	if c.editor != nil || c.confirm || c.help || c.detail || c.task != nil || c.problem != "" {
		return
	}
	if y == 3 && c.client != nil {
		for tab, span := range c.boardTabs() {
			if x-left < len(span) {
				c.tab = tab
				c.filter = ""
				c.refresh()
				return
			}
			left += len(span) + 3
			if x < left {
				return
			}
		}
	}
	if y >= 5 && c.rowStep > 0 {
		i := (y - 5) / c.rowStep
		if i < c.pageSize && c.firstRow+i < len(c.rows) {
			c.cursor = c.firstRow + i
			c.detail = true
			c.scroll = 0
		}
	}
}
