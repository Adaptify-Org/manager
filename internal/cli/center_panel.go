package cli

import "github.com/gdamore/tcell/v2"

// Keep the normal chat's line length on large displays; use the extra space
// for the partner's tools. On small screens keep one readable view at a time.
type partnerPanel struct {
	left, chatWidth, right, panelWidth int
}

func (c *center) panel(w int) (partnerPanel, bool) {
	ch := c.chat
	if w < 80 || ch == nil || ch.direct == nil || (ch.inspect == nil && ch.menu == nil && ch.direct.dock == nil) {
		return partnerPanel{}, false
	}
	width := min(167, w-4)
	left := (w - width) / 2
	side := min(56, max(34, width*2/5))
	main := width - side - 3
	return partnerPanel{left: left, chatWidth: main, right: left + main + 3, panelWidth: side}, true
}

func (c *center) contentBounds(w int) (int, int) {
	if p, ok := c.panel(w); ok {
		return p.left, p.right + p.panelWidth - p.left
	}
	width := min(108, w-4)
	return (w - width) / 2, width
}

func (c *center) drawPanel(s tcell.Screen, p partnerPanel, accent, warning tcell.Style, h int) {
	main := func(y int, style tcell.Style, text string) { line(s, p.left, y, p.chatWidth, style, text) }
	side := func(y int, style tcell.Style, text string) { line(s, p.right, y, p.panelWidth, style, text) }
	ch := c.chat
	// Only dock when a side panel was actually shown. A narrow full-screen
	// command should not leave a new panel behind on a later resize.
	if ch.direct.dock == nil {
		ch.direct.dock = &signatureView{page: "context", live: true}
	}
	c.drawConversation(s, main, accent, warning, p.left, p.chatWidth, h)
	for y := 1; y < h-1; y++ {
		s.SetContent(p.right-2, y, '│', nil, tcell.StyleDefault.Dim(true))
	}
	if c.chat.menu != nil {
		c.pageSize = h - 6
		c.chat.drawCommands(side, accent, h)
	} else {
		v := ch.inspect
		if v == nil {
			v = ch.direct.dock
		}
		c.drawSignature(v, side, accent, warning, p.panelWidth, h)
	}
}
