// Satisfies: S2.7.6. Pane movement never creates, closes or resizes a pane.
package cli

import (
	"os"
	"time"

	"github.com/gdamore/tcell/v2"
)

type paneID uint8

const (
	chatPane paneID = iota
	sidePane
	shellPane
)

type workspaceFocus struct {
	hover            paneHover
	picking          bool
	candidate, above paneID
}
type paneGrid struct{ side, shell bool }

func (a *terminalApp) grid() paneGrid {
	w, h := a.frame.Screen.Size()
	top, visible := a.paneLayout(w, h)
	_, side := a.partner.panel(w)
	return paneGrid{side: side && top >= 11, shell: visible && top >= 11}
}
func (a *terminalApp) pane() paneID {
	if a.dock.focus {
		return shellPane
	}
	ch := a.partner.chat
	if ch.menu != nil || ch.inspect != nil && !ch.editing {
		return sidePane
	}
	return chatPane
}
func (g paneGrid) neighbor(p, above paneID, key string) paneID {
	switch key {
	case "Left", "h":
		if p == sidePane && g.side {
			return chatPane
		}
	case "Right", "l":
		if p == chatPane && g.side {
			return sidePane
		}
	case "Down", "j":
		if p != shellPane && g.shell {
			return shellPane
		}
	case "Up", "k":
		if p == shellPane && g.shell {
			if above == sidePane && g.side {
				return sidePane
			}
			return chatPane
		}
	}
	return p
}
func (a *terminalApp) focusPane(p paneID) {
	c := a.partner
	ch := c.chat
	d := ch.direct
	g := a.grid()
	from := a.pane()
	if from == p || !ch.panelTabsAvailable() || p == sidePane && !g.side || p == shellPane && !g.shell {
		return
	}
	c.pendingG, c.count = false, 0
	c.controls = nil
	if p == shellPane {
		a.workspace.above = from
		a.dock.focus = true
		if !ch.editing {
			a.dock.tabs[a.dock.index].normal = true
		}
		return
	}
	a.dock.focus = false
	if from == shellPane && a.pane() == p {
		return
	}
	if p == chatPane {
		if ch.menu != nil || ch.inspect != nil {
			write := ch.menu != nil && ch.menu.wasEditing || ch.inspect != nil && ch.inspect.wasEditing
			ch.focusChat(write)
		}
		return
	}

	if d.taskTab != nil {
		ch.menu = &chatMenu{wasEditing: ch.editing, tasks: d.taskTab}
		ch.editing = false
	} else {
		ch.openInspector()
	}
}
func direction(k *tcell.EventKey) string {
	switch k.Key() {
	case tcell.KeyLeft, tcell.KeyRight, tcell.KeyUp, tcell.KeyDown:
		return tcell.NewEventKey(k.Key(), 0, 0).Name()
	case tcell.KeyRune:
		switch k.Rune() {
		case 'h', 'j', 'k', 'l':
			return string(k.Rune())
		}
	}
	return ""
}

// A passive move is not a click. Only content can take focus; tabs,
// dividers, chrome and collapsed panes require an explicit action.
type paneHover struct {
	ready    <-chan time.Time
	x, y     int
	from, to paneID
}

// Pointer focus carries the current mode, not the previous mode of the
// destination. Only plain input fields can be suspended, never a review.
func (ch *centerChat) movableInput() bool {
	return ch.panelTabsAvailable() || ch.menu != nil && ch.menu.tasks != nil && ch.menu.tasks.editor != nil && ch.menu.tasks.newIdea
}
func (ch *centerChat) suspendSideInput() {
	if ch.menu != nil && ch.menu.tasks != nil {
		m := ch.menu.tasks
		if m.editor != nil && m.newIdea {
			if m.editor.GetTextLength() > 0 {
				ch.pausedIdea = m.editor
			}
			m.editor = nil
		}
	}
}
func (a *terminalApp) pointerFocus(target paneID) {
	ch := a.partner.chat
	if target == a.pane() || !ch.movableInput() {
		return
	}
	write := inputLabel(a.focusLabel())
	ch.suspendSideInput()
	a.focusPane(target)
	if a.pane() != target {
		return
	}
	switch target {
	case shellPane:
		a.dock.tabs[a.dock.index].normal = !write
	case chatPane:
		ch.focusChat(write)
	// A Board is a list. A click is never an instruction to create a note.
	case sidePane:
		if write && ch.direct.taskTab == nil {
			ch.enterPaneInput()
		}
	}
}

func (a *terminalApp) hoverTarget(x, y int) (paneID, bool) {
	if a.partner == nil || a.active != a.partner || a.native || a.discardPaste || a.partner.pasting || a.mouse.down || a.workspace.picking {
		return 0, false
	}
	d := &a.dock
	ch := a.partner.chat
	if ch.direct.outline != nil && ch.direct.outline.focus || d.dragging || d.pasting || d.closing || d.review != nil || !ch.movableInput() || ch.reset || ch.diff != nil || ch.pendingReview() != "" {
		return 0, false
	}
	w, h := a.frame.Screen.Size()
	header, visible := a.paneLayout(w, h)
	bottom := chatHeight(header, visible)
	left, width := a.partner.contentBounds(w)
	if w < 38 || bottom < 11 || x < left || x >= left+width || y <= 0 || y >= h {
		return 0, false
	}
	if visible && y > header {
		return shellPane, true
	}
	if y <= 1 || y >= bottom-2 {
		return 0, false
	}
	if panel, split := a.partner.panel(w); split {
		if x >= panel.right {
			// Do not steal a typing user's keys for Board actions on hover.
			if ch.direct.taskTab != nil && inputLabel(a.focusLabel()) {
				return 0, false
			}
			return sidePane, true
		}
		if x < panel.left || x >= panel.left+panel.chatWidth {
			return 0, false
		}
	} else if a.pane() == sidePane || ch.menu != nil || ch.inspect != nil {
		// The side view replaces chat in a narrow window.
		return sidePane, true
	}
	return chatPane, true
}

func (a *terminalApp) trackHover(m *tcell.EventMouse) bool {
	if a.partner != nil && m.Buttons() == tcell.ButtonNone {
		if o := a.partner.chat.direct.outline; o != nil && o.pressed {
			o.pressed = false
			return true
		}
	}
	// tcell uses ButtonNone for both motion and release. Captured releases
	// must still reach the selection, button or divider that owns the press.
	if m.Buttons() != tcell.ButtonNone || a.mouse.down || a.dock.dragging {
		return false
	}
	x, y := m.Position()
	target, ok := a.hoverTarget(x, y)
	if !ok || m.Modifiers() != 0 || target == a.pane() {
		a.workspace.hover = paneHover{}
		return true
	}
	a.workspace.hover = paneHover{ready: time.After(200 * time.Millisecond), x: x, y: y, from: a.pane(), to: target}
	return true
}

func (a *terminalApp) applyHover() bool {
	h := a.workspace.hover
	a.workspace.hover = paneHover{}
	if h.ready == nil {
		return false
	}
	target, ok := a.hoverTarget(h.x, h.y)
	if !ok || target != h.to || a.pane() != h.from {
		return false
	}
	a.pointerFocus(target)
	return a.pane() == target
}

type dividerDrag uint8

const (
	noDivider dividerDrag = iota
	columnDivider
	rowDivider
)

// Capture on press, before pane focus, text selection or shell buttons.
// A captured drag stays a drag even if the pointer crosses another pane.
func (a *terminalApp) resizeDivider(ev *tcell.EventMouse) bool {
	m := &a.mouse
	ch := a.partner.chat
	x, y := ev.Position()
	w, h := a.frame.Screen.Size()
	header, visible := a.paneLayout(w, h)
	bottom := chatHeight(header, visible)
	panel, split := a.partner.panel(w)
	if m.resize == noDivider && (m.down || ev.Buttons() != tcell.Button1 || a.dock.dragging) {
		return false
	}
	if a.native || a.discardPaste || a.partner.pasting || a.dock.pasting || a.dock.review != nil || a.dock.closing || ch.previewQuestion() || ch.dialog().title != "" || bottom < 11 || w < 38 {
		if m.resize == noDivider {
			return false
		}
		if ev.Buttons() == tcell.ButtonNone {
			*m = pointerState{}
		}
		return true
	}
	if m.resize == noDivider {
		var axis dividerDrag
		switch {
		case visible && y == bottom && x >= workspaceInset-1 && x <= w-workspaceInset:
			axis = rowDivider
		case split && y > 0 && y < bottom && x >= panel.right-3 && x < panel.right:
			axis = columnDivider
		default:
			return false
		}
		*m = pointerState{down: true, resize: axis, x0: x, y0: y, x1: panel.chatWidth}
		a.partner.controls = nil
		a.workspace.picking = false
		return true
	}
	if ev.Buttons() == tcell.ButtonNone {
		defer func() { *m = pointerState{} }()
	} else if ev.Buttons() != tcell.Button1 {
		return true
	}
	switch m.resize {
	case columnDivider:
		if split {
			total := panel.chatWidth + panel.panelWidth
			main := max(38, min(total-34, m.x1+x-m.x0))
			if main != panel.chatWidth {
				ch.direct.chatPercent = max(minSplit, min(maxSplit, (100*main+total/2)/total))
			}
		}
	case rowDivider:
		if visible && y != bottom {
			a.dock.height = max(5, min(h-12, h-y-1))
		}
	}
	return true
}

func (a *terminalApp) workspaceInput(ev tcell.Event) bool {
	if a.partner == nil || a.active != a.partner {
		return false
	}
	if mouse, ok := ev.(*tcell.EventMouse); ok && a.resizeDivider(mouse) {
		return true
	}
	if a.mouse.resize != noDivider {
		a.mouse = pointerState{}
	}
	ch := a.partner.chat
	ws := &a.workspace
	if a.native || a.discardPaste || a.partner.pasting || a.dock.pasting || a.dock.review != nil || a.dock.closing || a.mouse.down || !ch.panelTabsAvailable() {
		ws.picking = false
		return false
	}
	k, ok := ev.(*tcell.EventKey)
	if !ok {
		ws.picking = false
		return false
	}
	g := a.grid()
	p := a.pane()
	if p == shellPane && (!g.shell || a.dock.full) {
		return false
	}
	if p == shellPane && (ch.menu != nil || ch.inspect != nil) {
		ws.above = sidePane
	}
	key := direction(k)
	// Writing is a mode change, never the second half of a navigation prefix.
	// Terminals can report a rapid Escape followed by i as Alt-i.
	writeKey := k.Key() == tcell.KeyRune && k.Rune() == 'i' &&
		(k.Modifiers() == tcell.ModAlt || k.Modifiers() == 0 && (!ch.editing || ws.picking))
	if writeKey && p != shellPane && !ch.reset && ch.diff == nil {
		ws.picking = false
		a.partner.pendingG, a.partner.count = false, 0
		ch.enterPaneInput()
		return true
	}
	if p != shellPane && k.Key() == tcell.KeyEscape {
		a.partner.pendingG, a.partner.count = false, 0
	}
	if ws.picking {
		switch {
		case k.Key() == tcell.KeyEscape:
			ws.picking = false
		case k.Key() == tcell.KeyEnter:
			ws.picking = false
			a.focusPane(ws.candidate)
		case key != "":
			if ws.candidate != shellPane {
				ws.above = ws.candidate
			}
			ws.candidate = g.neighbor(ws.candidate, ws.above, key)
		case k.Key() == tcell.KeyCtrlC:
			ws.picking = false
			return false
		}
		return true
	}
	normal := p != shellPane && !ch.editing || p == shellPane && a.dock.normalMode()
	if normal && k.Key() == tcell.KeyRune && k.Rune() == ' ' && k.Modifiers() == 0 {
		ws.picking = true
		ws.candidate = p
		if p != shellPane {
			ws.above = p
		}
		return true
	}
	if key != "" && (k.Modifiers() == tcell.ModAlt || normal && k.Modifiers() == 0 && (key == "h" || key == "l" || key == "Left" || key == "Right")) {
		if p != shellPane {
			ws.above = p
		}
		a.focusPane(g.neighbor(p, ws.above, key))
		return true
	}
	return false
}

// Paint one rail per boundary, in the existing gutters. A shared divider
// belongs to both neighbors; focusing either one lights it without shifting it.
func (a *terminalApp) drawPaneFocus(w, top int) {
	if a.active != a.partner || a.partner == nil || top < 11 || w < 38 {
		return
	}
	active := tcell.StyleDefault.Bold(true)
	idle := tcell.StyleDefault.Dim(true)
	writing := !a.native && !a.workspace.picking && inputLabel(a.focusLabel()) && !a.partner.chat.previewQuestion()
	if os.Getenv("NO_COLOR") == "" && a.frame.Colors() > 0 {
		color := tcell.ColorAqua
		if writing {
			color = tcell.ColorLime
			idle = idle.Foreground(tcell.ColorGreen)
		}
		active = active.Foreground(color)
	}
	focus := a.pane()
	if a.workspace.picking {
		focus = a.workspace.candidate
		active = active.Reverse(true)
	}
	if o := a.partner.chat.direct.outline; o != nil && o.focus && a.partner.workWidth(w) > 0 {
		writing = false
	}
	overlay := a.partner.chat.dialog().title != "" || a.partner.chat.previewQuestion()
	highlight := !a.native
	rail := func(x, first, end int, focused bool) {
		style := idle
		if focused && highlight {
			style = active
		}
		for y := first; y < end; y++ {
			a.frame.SetContent(x, y, '│', nil, style)
		}
	}
	left, width := a.partner.contentBounds(w)
	panel, split := a.partner.panel(w)
	bottom := a.frame.viewHeight
	if !overlay {
		chatLeft := left
		if split && panel.left > left {
			chatLeft = panel.left
			rail(panel.left-2, 1, bottom, focus == chatPane)
		}
		rail(left-1, 1, bottom, focus == chatPane && chatLeft == left || !split && focus == sidePane)
		if split {
			rail(panel.right-2, 1, bottom, focus != shellPane)
		}
		rail(left+width, 1, bottom, focus == sidePane || !split && focus == chatPane)
		if writing && focus == chatPane {
			right := left + width
			if split {
				right = panel.right - 2
			}
			if chatLeft > left {
				chatLeft--
			}
			a.drawComposerOutline(chatLeft, right, bottom, active)
		}
		if split && highlight {
			handle := active.Reverse(a.mouse.resize == columnDivider)
			a.frame.SetContent(panel.right-2, bottom/2, '↔', nil, handle)
		}
	}
	_, h := a.frame.Screen.Size()
	if bottom < top {
		bar := active
		if a.mouse.resize == rowDivider {
			bar = active.Reverse(true)
		}
		a.frame.SetContent(left-1, bottom, '├', nil, bar)
		for x := left; x < left+width; x++ {
			a.frame.SetContent(x, bottom, '─', nil, bar)
		}
		if split && !overlay {
			a.frame.SetContent(panel.right-2, bottom, '┴', nil, bar)
			if panel.left > left {
				a.frame.SetContent(panel.left-2, bottom, '┴', nil, bar)
			}
		}
		a.frame.SetContent(left+width, bottom, '┤', nil, bar)
		a.frame.SetContent(left+width-3, bottom, '↕', nil, bar)
	}
	if top < h {
		rail(left-1, top, h, focus == shellPane)
		rail(left+width, top, h, focus == shellPane)
	}
}

const writeBadge = " WRITE "
const writeHint = "Esc  Normal"
const cacheBadgeGap = len(writeBadge) + 2 + len(writeHint) + 2

// Join the existing pane rails. Leave the badge, hint and draft cells alone.
func (a *terminalApp) drawComposerOutline(left, right, h int, style tcell.Style) {
	rule := func(start, y int) {
		for x := start; x < right; x++ {
			a.frame.SetContent(x, y, '─', nil, style)
		}
		a.frame.SetContent(right, y, '┤', nil, style)
	}
	if h >= 14 {
		a.frame.SetContent(left-1, h-7, '├', nil, style)
		rule(left, h-7)
	}
	end := right
	if label := a.partner.chat.direct.cache.badge(right - left - cacheBadgeGap); label != "" {
		end -= len(label) + 1
	}
	for x := left + cacheBadgeGap - 1; x < end; x++ {
		a.frame.SetContent(x, h-3, '─', nil, style)
	}
	a.frame.SetContent(right, h-3, '┤', nil, style)
}
