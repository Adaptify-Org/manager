package cli

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

// Pane UI state belongs to the event loop. PTY readers only invalidate the
// display, never mutate the chat, composer or clipboard.
type terminalDock struct {
	shellDir                        string // local task cwd captured before handing tabs to a replacement UI
	remote                          *tabClient
	requests                        chan *terminalRequest
	review                          *terminalRequest
	tabs                            []*paneShell
	index, height                   int
	focus, collapsed, full, closing bool
	dragging                        bool
	dragY                           int
	pasted                          strings.Builder
	pasting, rejected               bool
	changed                         chan struct{}
	buttons                         []paneButton
}

func (d *terminalDock) normalMode() bool { return len(d.tabs) > 0 && d.tabs[d.index].normal }

type paneButton struct {
	start, end int
	action     string
	tab        int
}

func (a *terminalApp) paneLayout(w, h int) (top int, visible bool) {
	d := &a.dock
	if a.partner == nil || a.active != a.partner || len(d.tabs) == 0 || h < 5 || w < 24 {
		return h, false
	}
	if d.collapsed {
		return h - 1, false
	}
	return d.header(h), true
}

// The header is below a dedicated separator. Leave at least eleven chat
// rows and, even on a sixteen-row screen, three rows for shell output.
func (d *terminalDock) header(h int) int {
	if d.review != nil || d.full || h < 16 {
		return 0
	}
	size := d.height
	if size == 0 {
		size = h * 2 / 5
	}
	return max(12, h-max(5, size))
}

func chatHeight(header int, visible bool) int {
	if visible && header > 0 {
		return header - 1
	}
	return header
}

func (a *terminalApp) openTerminal(newTab bool) {
	if a.partner == nil || a.active != a.partner {
		return
	}
	d := &a.dock
	if newTab || len(d.tabs) == 0 {
		if len(d.tabs) >= 6 {
			a.flash("Six terminals open · close one first")
			return
		}
		if d.changed == nil {
			d.requests = make(chan *terminalRequest)
			a.partner.chat.direct.dockView = d
			d.changed = make(chan struct{}, 1)
			if d.remote != nil {
				d.changed = d.remote.changed
			}
		}
		w, h := a.frame.Screen.Size()
		header := d.header(h)
		_, w = a.shellBounds(w, header)
		shell, err := d.openShell(max(24, w), max(1, h-header-1))
		if err != nil {
			a.flash("Cannot start local shell")
			return
		}
		d.tabs = append(d.tabs, shell)
		d.index = len(d.tabs) - 1
	}
	d.focus, d.collapsed, d.closing = true, false, false
	d.tabs[d.index].normal = false
	a.feedback = ""
}
func (a *terminalApp) flash(text string) {
	a.feedback = text
	a.until = time.Now().Add(2 * time.Second)
}
func (d *terminalDock) stop() {
	for _, p := range d.tabs {
		p.stop()
	}
	d.tabs = nil
}
func (a *terminalApp) closeTerminal() {
	d := &a.dock
	p := d.tabs[d.index]
	if !p.exited() && !d.closing {
		d.closing = true
		d.focus = true
		d.collapsed = false
		return
	}
	p.stop()
	d.tabs = append(d.tabs[:d.index], d.tabs[d.index+1:]...)
	d.closing = false
	if len(d.tabs) == 0 {
		*d = terminalDock{remote: d.remote}
		return
	}
	d.index = min(d.index, len(d.tabs)-1)
	for i, p := range d.tabs {
		p.slot = i
	}
}

// A maximized shell has no neighboring pane, so it gets every column.
func (a *terminalApp) shellBounds(w, top int) (int, int) {
	if top == 0 || w < 38 {
		return 0, w
	}
	return a.partner.contentBounds(w)
}

func (a *terminalApp) drawTerminal(w, h, top int, visible bool) {
	d := &a.dock
	if top >= h {
		return
	}
	left, w := a.shellBounds(w, top)
	p := d.tabs[d.index]
	style := tcell.StyleDefault
	active := style.Bold(true)
	for x := 0; x < w; x++ {
		a.frame.SetContent(left+x, top, ' ', nil, style)
	}
	d.buttons = d.buttons[:0]
	button := func(x int, label, action string, tab int, highlight bool) int {
		n := uniseg.StringWidth(label)
		st := style
		if highlight {
			st = active.Reverse(action != "tab" || d.focus)
		}
		line(&a.frame, left+x, top, n, st.Underline(true), label)
		d.buttons = append(d.buttons, paneButton{left + x, left + x + n, action, tab})
		return x + n
	}
	if d.review != nil {
		a.drawTerminalReview(w, h, top)
		return
	}
	if visible {
		p.paint(&a.frame, left, top+1, w, h-top-1, d.focus && !p.normal)
		if d.focus && p.normal {
			a.frame.HideCursor()
		}
	}
	if d.closing {
		line(&a.frame, left, top, max(1, w-16), active, " Close terminal and stop its jobs?")
		button(w-16, " Cancel ", "cancel", 0, false)
		button(w-8, " Close ", "close", 0, true)
		a.frame.HideCursor()
		return
	}
	if !visible {
		msg := " Terminal · Open "
		if p.exited() {
			msg = " Terminal · Exited · Open "
		}
		button(0, msg, "open", 0, false)
		return
	}
	x := 0
	if top == 0 {
		x = button(0, " Chat ", "chat", 0, false)
	}
	right := w - 9
	button(right, " − ", "min", 0, false)
	label := " □ "
	if d.full {
		label = " ↙ "
	}
	button(right+3, label, "max", 0, false)
	button(right+6, " × ", "close", 0, false)
	if w >= 68 {
		right -= 9
		button(right, []string{" Private ", " AskRead ", " AskBoth "}[p.access], "access", 0, p.access != 0)
	}
	// Keep a mode toggle reachable even in a maximized, narrow shell.
	tabEnd := right
	if d.focus && !p.exited() && right-x >= 8 {
		tabEnd -= 8
	}
	for i, t := range d.tabs {
		label := " " + strconv.Itoa(i+1) + " "
		if i == d.index && w >= 64 {
			name := t.name
			if t.exited() {
				name = "exited"
			}
			label = " " + strconv.Itoa(i+1) + ":" + runewidth.Truncate(name, 9, "…") + " "
		}
		if x+uniseg.StringWidth(label)+3 > tabEnd {
			label = " " + strconv.Itoa(i+1) + " "
		}
		if x+3 > tabEnd {
			break
		}
		x = button(x, label, "tab", i, i == d.index)
	}
	if x+3 <= tabEnd {
		x = button(x, " + ", "new", 0, false)
	}
	if d.focus && right-x < 8 && right-x >= 1 && !p.exited() {
		label := "I"
		if p.normal {
			label = "N"
		}
		button(x, label, "mode", d.index, true)
	} else if right-x >= 8 && !p.exited() {
		label := " INPUT "
		if p.normal {
			label = " NORMAL "
		}
		if !d.focus {
			label = " Type   "
		}
		start := left + x
		n := len(label)
		mode := modeStyle(&a.frame, !p.normal)
		if !d.focus {
			mode = style.Underline(true)
		}
		line(&a.frame, start, top, n, mode, label)
		d.buttons = append(d.buttons, paneButton{start, start + n, "mode", d.index})
		x += n
		if d.focus && right-x >= 12 {
			hint := "Esc normal"
			if p.normal {
				hint = "i input"
			} else if p.altScreen() {
				hint = "Esc to app"
			}
			line(&a.frame, left+x+1, top, right-x-1, style, hint)
			x += len(hint) + 1
		}
	}
	if right-x > 18 && top > 0 {
		line(&a.frame, left+x+1, top, right-x-1, style.Dim(true), "↕ Drag divider")
	}
}

func (a *terminalApp) terminalMouse(ev *tcell.EventMouse, w, h, top int, visible bool) bool {
	d := &a.dock
	x, y := ev.Position()
	b := ev.Buttons()
	if d.dragging {
		if b == tcell.ButtonNone {
			d.dragging = false
			return true
		}
		if b == tcell.Button1 && d.dragY >= 0 && y != d.dragY {
			d.full = false
			d.height = max(5, min(h-12, h-y))
		}
		return true
	}
	if a.mouse.down {
		return false
	}
	if b == tcell.Button1 && y == 0 && a.terminalX > 0 && x >= a.terminalX && x < a.terminalX+8 && top != 0 {
		a.openTerminal(false)
		return true
	}
	if len(d.tabs) == 0 || top >= h {
		return false
	}
	left, width := a.shellBounds(w, top)
	if y >= top && (x < left || x >= left+width) {
		return true
	}
	if y == top {
		if b != tcell.Button1 {
			return true
		}
		d.dragging = true
		d.dragY = y
		for _, btn := range d.buttons {
			if x < btn.start || x >= btn.end {
				continue
			}
			switch btn.action {
			case "chat":
				d.focus = false
				d.collapsed = h < 16
				if a.partner.chat.panelTabsAvailable() {
					a.partner.chat.focusChat(true)
				}
				d.full = false
			case "new":
				a.openTerminal(true)
			case "open":
				a.openTerminal(false)
			case "mode":
				p := d.tabs[d.index]
				p.normal = d.focus && !p.normal
				if !p.normal {
					p.scroll = 0
				}
				d.focus = true
			case "tab":
				d.index = btn.tab
				d.focus = true
			case "min":
				d.focus = false
				d.collapsed = true
				d.full = false
			case "max":
				d.full = !d.full
				d.focus = true
			case "close":
				a.closeTerminal()
			case "cancel":
				d.closing = false
			case "access":
				p := d.tabs[d.index]
				session := a.partner.chat.direct.session
				if p.access != 0 && a.partner.chat.pendingTurn() {
					p.access = 0
				} else if !session.CanShareTerminal() {
					a.flash("Sharing needs Live Bash")
					return true
				} else if a.partner.chat.pendingTurn() {
					a.flash("Enable sharing between turns")
					return true
				} else {
					p.access = (p.access + 1) % 3
				}
				p.grantID, p.grantModel = session.ID, session.Model
				p.generation++
				a.flash([]string{"Private · no terminal tools", "Ask to share screen · click again for proposals", "Ask to share or propose · click to revoke"}[p.access])
			}
			d.dragY = -1
			return true
		}
		return true
	}
	if d.closing {
		return true
	}
	if visible && y > top {
		if b == tcell.Button1 {
			if !d.focus && top > 0 && a.partner.chat.movableInput() {
				a.pointerFocus(shellPane)
			} else {
				d.focus = true
			}
			a.mouse = pointerState{down: true, x0: x, y0: y, x1: x, y1: y, paneStart: left, paneEnd: left + width, firstRow: top + 1, lastRow: h}
			return true
		}
		if b == tcell.WheelDown || b == tcell.WheelUp {
			p := d.tabs[d.index]
			if b == tcell.WheelUp {
				p.scroll += 3
			} else {
				p.scroll = max(0, p.scroll-3)
			}
		}
		return true
	}
	if b == tcell.Button1 && d.focus {
		if y > 0 && a.partner.chat.movableInput() {
			target := chatPane
			if panel, ok := a.partner.panel(w); ok && x >= panel.right {
				target = sidePane
			}
			a.pointerFocus(target)
		} else {
			d.focus = false
		}
	}
	return false
}

func (a *terminalApp) terminalInput(ev tcell.Event) bool {
	if a.partner == nil || a.active != a.partner || a.native || a.discardPaste || a.active.pasting {
		return false
	}
	d := &a.dock
	w, h := a.frame.Screen.Size()
	top, visible := a.paneLayout(w, h)
	if _, ok := ev.(*tcell.EventResize); ok {
		d.dragging = false
		return false
	}
	if d.review != nil {
		return a.terminalReviewInput(ev, w, h, top)
	}
	if m, ok := ev.(*tcell.EventMouse); ok {
		return d.pasting || a.terminalMouse(m, w, h, top, visible)
	}
	if paste, ok := ev.(*tcell.EventPaste); ok && (d.focus || d.pasting) {
		if paste.Start() {
			d.pasted.Reset()
			d.rejected = d.closing || d.normalMode()
			d.pasting = true
		} else if d.pasting {
			if !d.rejected && len(d.tabs) > 0 {
				p := d.tabs[d.index]
				p.paste(d.pasted.String())
			}
			d.pasted.Reset()
			d.pasting = false
		}
		return true
	}
	k, ok := ev.(*tcell.EventKey)
	if !ok {
		return false
	}
	if d.pasting {
		if d.pasted.Len() >= 65536 {
			d.rejected = true
			return true
		}
		switch {
		case k.Key() == tcell.KeyRune && unicode.IsPrint(k.Rune()):
			d.pasted.WriteRune(k.Rune())
		case k.Key() == tcell.KeyEnter || k.Key() == tcell.KeyCtrlJ:
			d.pasted.WriteByte('\n')
		case k.Key() == tcell.KeyTab:
			d.pasted.WriteByte('\t')
		default:
			d.rejected = true
		}
		return true
	}
	if d.closing {
		if k.Key() == tcell.KeyRune && k.Rune() == 'y' {
			a.closeTerminal()
		} else {
			d.closing = false
		}
		return true
	}
	if k.Key() == tcell.KeyCtrlRightSq {
		if d.focus {
			d.focus, d.full = false, false
			if h < 16 {
				d.collapsed = true
			}
		} else {
			a.openTerminal(false)
		}
		return true
	}
	if !d.focus {
		return false
	}
	if !visible {
		return true
	}
	p := d.tabs[d.index]
	if p.exited() {
		if k.Key() == tcell.KeyEnter {
			a.closeTerminal()
		}
		return true
	}
	// Full-screen programs (Vim, less, etc.) own Escape. The mode
	// button remains available without injecting a key into the program.
	if !p.normal && k.Key() == tcell.KeyRune && k.Rune() == 'i' && k.Modifiers() == tcell.ModAlt && !p.altScreen() {
		p.scroll = 0
		return true
	}
	if !p.normal && k.Key() == tcell.KeyEscape && !p.altScreen() {
		p.normal = true
		return true
	}
	if p.normal {
		switch k.Key() {
		case tcell.KeyRune:
			switch k.Rune() {
			case 'i':
				p.normal = false
				p.scroll = 0
			case 'j':
				p.scroll = max(0, p.scroll-1)
			case 'k':
				p.scroll++
			}
		case tcell.KeyUp:
			p.scroll++
		case tcell.KeyDown:
			p.scroll = max(0, p.scroll-1)
		case tcell.KeyPgUp:
			p.scroll += h - top - 1
		case tcell.KeyPgDn:
			p.scroll = max(0, p.scroll-(h-top-1))
		case tcell.KeyHome:
			p.scroll = 1 << 20
		case tcell.KeyEnd:
			p.scroll = 0
		case tcell.KeyEscape:
			d.focus, d.full = false, false
			if h < 16 {
				d.collapsed = true
			}
		}
		return true
	}
	if k.Modifiers()&tcell.ModShift != 0 && (k.Key() == tcell.KeyPgUp || k.Key() == tcell.KeyPgDn) {
		step := h - top - 1
		if k.Key() == tcell.KeyPgUp {
			p.scroll += step
		} else {
			p.scroll = max(0, p.scroll-step)
		}
		return true
	}
	p.key(k)
	return true
}
