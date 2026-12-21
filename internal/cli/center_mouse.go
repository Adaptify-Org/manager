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
	resize             dividerDrag
	dialog             *signatureView
	firstRow, lastRow  int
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
	if !m.down || m.resize != noDivider || m.draft != nil || m.x0 == m.x1 && m.y0 == m.y1 {
		return false
	}
	if m.lastRow > 0 && (y < m.firstRow || y >= m.lastRow) {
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
	if a.mouse.lastRow > 0 {
		top = max(top, a.mouse.firstRow)
		bottom = min(bottom, a.mouse.lastRow-1)
	}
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
			left, _ := a.active.contentBounds(w)
			row = strings.TrimPrefix(row, strings.Repeat(" ", left))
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
	a.feedback = "Copy sent"
}

func (a *terminalApp) pointer(ev *tcell.EventMouse) {
	x, y := ev.Position()
	m := &a.mouse
	c := a.active
	ch := c.chat
	if ch != nil && ch.previewQuestion() && !m.down && ev.Buttons() == tcell.Button1 {
		for _, hit := range ch.direct.previewHits {
			if hit.y == y && x >= hit.x && x < hit.x+hit.width {
				if hit.key == "Enter" {
					ch.reviewClarification()
				} else {
					ch.direct.deferred = true
				}
				return
			}
		}
		return
	}
	if ch != nil && ch.dialog().title != "" {
		switch ev.Buttons() {
		case tcell.WheelDown:
			ch.inspect.scroll += 3
		case tcell.WheelUp:
			ch.inspect.scroll = max(0, ch.inspect.scroll-3)
		case tcell.Button1:
			if !m.down {
				*m = pointerState{down: true, x0: x, y0: y, dialog: ch.inspect}
			}
		case tcell.ButtonNone:
			if m.down && m.dialog == ch.inspect && m.x0 == x && m.y0 == y {
				for _, b := range ch.inspect.hits {
					if b.y == y && x >= b.x && x < b.x+b.width {
						c.dialogAction(b.key)
						break
					}
				}
			}
			*m = pointerState{}
		}
		return
	}
	if m.dialog != nil {
		*m = pointerState{}
		return
	}
	switch ev.Buttons() {
	case tcell.WheelDown, tcell.WheelUp:
		c.controls = nil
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
			if x < p.left && ch.direct.railVisible {
				if ch.menu != nil && ch.menu.tasks != nil && ch.menu.tasks.nav != nil {
					c.chatsKey(tcell.NewEventKey(key, 0, 0))
				}
				return
			}
			if x < p.right-2 {
				ch.scroll = min(ch.bottom, max(0, ch.scroll+delta))
				ch.direct.follow = ch.scroll == ch.bottom
				return
			}
			if ch.inspect == nil && ch.panelTabsAvailable() && ch.direct.taskTab != nil {
				m := ch.direct.taskTab
				if m.browser != nil {
					m.browser.move(delta)
					return
				}
				m.manual = true
				m.first = max(0, m.first+delta)
				return
			}
			if ch.inspect == nil && ch.menu == nil && ch.direct.dock != nil {
				ch.direct.dock.scroll = max(0, ch.direct.dock.scroll+delta)
				return
			}
		}
		if ch != nil && ch.managerView() != nil {
			if key == tcell.KeyUp {
				key = tcell.KeyPgUp
			} else {
				key = tcell.KeyPgDn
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
			*m = pointerState{down: true, x0: x, y0: y, lastRow: a.frame.viewHeight}
			w, _ := a.frame.Size()
			if ch != nil && ch.direct != nil && y > 0 {
				left, width := c.contentBounds(w)
				m.paneStart, m.paneEnd = left, left+width
			}
			if p, ok := c.panel(w); ok && y > 0 {
				if x < p.left && ch.direct.railVisible {
					m.paneStart, m.paneEnd = workspaceInset, p.left-3
				} else if x < p.right-2 {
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
		if m.firstRow > 0 {
			return
		}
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
			text := a.selection()
			a.copyText(text)
			a.clipIdea(text)
		} else if m.firstRow == 0 {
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
	if a.clickControl(x, y) {
		return
	}
	if y == 0 {
		if a.feedback != "" {
			return
		}
		if c == a.partner && c.chat.direct.question != nil && !c.chat.direct.question.answering && width >= 68 && x >= a.navEnd-6 && x < a.navEnd && c.chat.inspect == nil && c.chat.menu == nil {
			c.chat.reviewQuestion(c.chat.editing)
			return
		}
		if x < a.navEnd {
			if a.partner != nil {
				a.switchView()
			} else {
				c.handle(tcell.NewEventKey(tcell.KeyRune, 'p', 0))
			}
		} else if c == a.partner && a.inspectX > 0 && x >= a.inspectX && x < a.inspectX+7 && c.chat.menu == nil {
			c.toggleInspector()
		} else if c == a.partner && a.boardX > 0 && x >= a.boardX && x < a.boardX+5 && c.chat.inspect == nil && c.chat.menu == nil {
			c.openTasks()
		} else if a.copyX >= 0 && x >= a.copyX && a.canCopy() {
			turns := c.chat.turns
			a.copyText(turns[len(turns)-1].Reply)
		}
		return
	}
	if ch := c.chat; ch != nil {
		if p, ok := c.panel(w); ok && x < p.right {
			if ch.direct.railVisible && x < p.left {
				if x < p.left-3 && ch.canBrowseChats() && !a.dock.focus {
					if y == 1 && x >= workspaceInset+chatsWidth-6 {
						ch.direct.hideChats = true
					} else if id := ch.direct.taskTab.chatHits[y]; id != "" || y == 1 || y == h-2 {
						c.openChats(id)
					}
				}
				return
			}
			if ch.movableInput() && x < p.left+p.chatWidth && y > 0 && y < h-2 {
				a.pointerFocus(chatPane)
				if y >= h-3-min(3, max(1, h-11)) {
					ch.focusChat(true)
				}
			}
			return
		}
		if p, ok := c.panel(w); ok && ch.movableInput() {
			if y == 1 {
				tab := (x - p.right) / p.tabWidth()
				if tab < len(panelLabels) {
					if tab == ch.direct.panelTab() && a.pane() == sidePane {
						return
					}
					ch.suspendSideInput()
					c.selectPanel(tab)
				} else if x >= p.right+p.panelWidth-6 {
					ch.suspendSideInput()
					if ch.menu != nil {
						ch.closeTasks()
					}
					c.toggleInspector()
				}
				return
			}
			if ch.direct.taskTab == nil && ch.menu == nil && y > 1 && y < h-2 && ch.inspect == nil {
				a.pointerFocus(sidePane)
				return
			}
			if ch.direct.taskTab != nil && ch.menu == nil {
				a.pointerFocus(sidePane)
			}
		}
		if ch.managerView() != nil {
			return
		}
		if ch.menu != nil && ch.menu.tasks != nil {
			m := ch.menu.tasks
			if m.nav != nil {
				c.clickChats(y)
				return
			}
			if m.work != nil {
				return
			}
			if f := m.browser; f != nil {
				idx := f.first + y - 3
				if y >= 3 && y < 3+f.height && idx < len(f.rows) {
					f.cursor = idx
					if ref := f.rows[idx].ref; ref.Valid() {
						m.openLinked(ch.direct, ref)
					} else {
						f.toggle(ch.direct)
					}
				}
				return
			}
			if picker := m.picker; picker != nil && picker.task == nil && y >= 4 && y < h-3 {
				idx := max(0, picker.cursor-picker.pageSize+1) + y - 4
				if idx < len(picker.rows) {
					picker.cursor = idx
				}
				return
			}
			if m.editor == nil && m.picker == nil && m.review == "" && y >= 3 && y < h-4 {
				if key := m.folderHits[y]; key != "" {
					m.openFolders(ch.direct, key)
					return
				}
				target, ok := m.hits[y]
				m.manual = !ok
				if ok {
					m.selectTarget(target)
					if target.work.Goal != "" {
						m.openWork(ch.direct, target.work, 0)
					}
				}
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
				c.controls = nil
				menu.index = target
			}
		} else if ch.direct != nil && ch.menu == nil && ch.inspect == nil && y > 0 && y < h-2 {
			ch.focusChat(ch.editing || y >= h-3-min(3, max(1, h-11)))
		} else if y == h-2 && ch.direct == nil && ch.menu == nil && ch.inspect == nil && ch.diff == nil && !ch.editing && !ch.reset && ch.run == nil {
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
