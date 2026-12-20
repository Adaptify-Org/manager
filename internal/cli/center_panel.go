package cli

import (
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"

	"manager/internal/direct"
)

// A dock is a layout preference. panelOpen is only the result of the last
// draw: resizing below 80 columns must not forget a previously open pane.
func (d *harnessView) panelLayout() direct.PanelLayout {
	return direct.PanelLayout{ChatPercent: d.chatPercent, Hidden: d.dock == nil, Team: d.teamView.visible, Tasks: d.taskTab != nil && !d.teamView.visible}
}

func (d *harnessView) restorePanel(p direct.PanelLayout) {
	d.lab = labPanel{}
	d.usage = usagePanel{}
	d.chatPercent = 0
	if validSplit(p.ChatPercent) {
		d.chatPercent = p.ChatPercent
	}
	d.dock = nil
	d.teamView.visible = p.Team
	d.taskTab = nil
	if p.Tasks || p.Team {
		d.taskTab, _ = d.loadTasks()
	}
	if !p.Hidden {
		d.dock = &signatureView{page: "context", live: true}
		d.scanSessions()
	}
}

const minSplit, maxSplit = 25, 75

func validSplit(n int) bool  { return n >= minSplit && n <= maxSplit }
func splitColumns(w int) int { return w - 2*workspaceInset - 3 }

// Layout is local presentation state, including while a worker is streaming.
func (c *center) setPanelSplit(arg string) {
	d := c.chat.direct
	switch arg {
	case "":
		c.notice = "/split 25–75 sets chat % · /split auto resets"
	case "auto":
		d.chatPercent = 0
		c.notice = "Automatic split · shared across tabs"
	default:
		n, err := strconv.Atoi(strings.TrimSuffix(arg, "%"))
		if err != nil || !validSplit(n) {
			c.notice = "Use /split 25–75 or /split auto"
			return
		}
		d.chatPercent = n
		c.notice = "Chat target · " + strconv.Itoa(n) + "%"
	}
}

// Keep the same two-cell outer gutters with or without a side pane. One
// cell holds the focus border; the other separates it from the screen edge.
const workspaceInset = 2

type partnerPanel struct {
	left, chatWidth, right, panelWidth int
}

func (c *center) panel(w int) (partnerPanel, bool) {
	ch := c.chat
	if w < 80 || ch == nil || ch.direct == nil || (ch.inspect == nil && ch.menu == nil && ch.direct.dock == nil) {
		return partnerPanel{}, false
	}
	// The split belongs to the workspace. Switching tabs or opening a menu
	// must not move the divider or rewrap the conversation.
	available := splitColumns(w)
	main := available - max(34, (w-2*workspaceInset)*2/5)
	if percent := ch.direct.chatPercent; percent != 0 {
		main = max(38, min(available-34, (available*percent+50)/100))
	}
	return partnerPanel{left: workspaceInset, chatWidth: main, right: workspaceInset + main + 3, panelWidth: available - main}, true
}

func (c *center) contentBounds(w int) (int, int) {
	return workspaceInset, w - 2*workspaceInset
}

// All four tabs and Hide fit even at the 34-column minimum.
func (p partnerPanel) tabWidth() int { return min(9, (p.panelWidth-6)/len(panelLabels)) }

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
	if ch.managerView() != nil {
		c.drawManager(s, side, accent, warning, p.right, p.panelWidth, h)
		return
	}
	if ch.menu != nil && ch.menu.tasks == nil {
		c.pageSize = h - 6
		c.drawCommands(side, accent, p.right, p.panelWidth, h)
		return
	}
	if ch.direct.taskTab != nil && ch.inspect == nil {
		c.drawTasks(s, side, accent, warning, p.right, p.panelWidth, h)
	} else {
		v := ch.inspect
		if v == nil {
			v = ch.direct.dock
		}
		c.drawSignature(s, v, side, accent, warning, p.right, p.panelWidth, h)
		if !v.live {
			return
		}
	}
	// Editors and reviews have their own heading and cannot be dismissed by
	// accidentally clicking a tab. Normal panels share the same hit targets.
	if !ch.movableInput() {
		return
	}
	for i, label := range panelLabels {
		style := tcell.StyleDefault.Underline(true)
		if i == ch.direct.panelTab() {
			style = accent.Reverse(ch.menu != nil || ch.inspect != nil && !ch.editing).Underline(true)
		}
		line(s, p.right+i*p.tabWidth(), 1, p.tabWidth()-1, style, label)
	}
	line(s, p.right+p.panelWidth-6, 1, 6, tcell.StyleDefault.Underline(true), "Hide ×")
}
