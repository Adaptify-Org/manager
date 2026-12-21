// Satisfies: S2.7.6. Focus is derived from the same state that owns input.
// A visible dock isn't necessarily focused and a preview is not a modal.
package cli

import (
	"os"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

func inputLabel(label string) bool {
	return strings.HasPrefix(label, "WRITE ·") || strings.HasPrefix(label, "INPUT ·")
}

// The current pane owns i. A local editor never borrows the chat draft.
func (ch *centerChat) enterPaneInput() {
	if !ch.panelTabsAvailable() {
		return
	}
	switch {
	case ch.menu != nil:
		if ch.menu.tasks.browser == nil {
			ch.writeIdea()
		}
	case ch.inspect != nil:
		return // Agent, Lab and Usage are read-only.
	default:
		ch.focusChat(true)
	}
}

// Keep the labels legible without color; color is a second mode cue.
func modeStyle(s tcell.Screen, writing bool) tcell.Style {
	style := tcell.StyleDefault.Bold(true).Reverse(true)
	if os.Getenv("NO_COLOR") != "" || s.Colors() == 0 {
		return style
	}
	bg := tcell.ColorAqua
	if writing {
		bg = tcell.ColorLime
	}
	return tcell.StyleDefault.Bold(true).Foreground(tcell.ColorBlack).Background(bg)
}

func (a *terminalApp) focusLabel() string {
	c := a.active
	if c == a.partner {
		switch {
		case a.dock.review != nil || a.dock.closing:
			return "REVIEW · Terminal"
		case a.dock.focus:
			if a.dock.normalMode() {
				return "NORMAL · Terminal"
			}
			return "INPUT · Terminal"
		}
	}
	ch := c.chat
	if ch == nil {
		switch {
		case c.editor != nil:
			return "WRITE · Center"
		case c.confirm || c.task != nil && c.task.prompt != "":
			return "REVIEW · Center"
		case c.help:
			return "NORMAL · Help"
		}
		return "NORMAL · Center"
	}
	if box := ch.dialog(); box.title != "" {
		return "REVIEW · " + strings.TrimSuffix(box.title, "?")
	}
	if m := ch.menu; m != nil {
		if v := m.manager; v != nil {
			if v.pending != nil {
				return "WORKING · Manager"
			}
			if v.normal {
				return "NORMAL · Manager"
			}
			if !v.writing() {
				return "REVIEW · Manager"
			}
			return "WRITE · Manager"
		}
		if b := m.tasks; b != nil {
			switch {
			case b.nav != nil:
				return "NORMAL · Chats"
			case b.editor != nil || b.review == taskScope:
				return "WRITE · Board"
			case b.work != nil && b.work.preview != "":
				return "REVIEW · Work"
			case b.review != "" || b.picker != nil:
				return "REVIEW · Board"
			}
			return "NORMAL · Board"
		}
		if m.providerIDs != nil || m.models != nil {
			return "MENU · Models"
		}
		if ch.direct != nil && ch.direct.sessions != nil {
			return "MENU · Sessions"
		}
		return "MENU · Commands"
	}
	if (ch.inspect != nil && !ch.inspect.live) || ch.diff != nil || ch.reset {
		return "REVIEW · Chat"
	}
	if ch.editing {
		return "WRITE · Chat"
	}
	if ch.inspect != nil {
		if ch.direct != nil {
			return "NORMAL · " + panelLabels[ch.direct.panelTab()]
		}
		return "NORMAL · Agent"
	}
	return "NORMAL · Chat"
}

func (ch *centerChat) focusChat(write bool) {
	if ch.direct == nil || !ch.panelTabsAvailable() {
		return
	}
	if ch.menu != nil {
		ch.closeTasks()
	}
	if v := ch.inspect; v != nil {
		if ch.direct.dock != nil {
			ch.direct.dock.scroll = v.scroll
			ch.direct.dock.timelineLast = v.timelineLast
		}
		ch.inspect = nil
	}
	ch.editing = write
}

func (ch *centerChat) pendingReview() string {
	d := ch.direct
	if d == nil {
		return ""
	}
	switch {
	case d.clarify != nil && !d.stopping:
		return "answer"
	case d.signIn != nil && !d.stopping:
		return "login"
	case d.question != nil && !d.question.answering:
		return "reply"

	}
	return ""
}

// Draw and hit-test the exact same cells. Only UI-owned actions are ever
// registered; neither provider text nor terminal output can create a button.
// Do not replay a label against a different menu, selection, confirmation
// or turn if the view changed between painting and releasing the pointer.
type focusOwner struct {
	chat             *centerChat
	run              *centerTask
	menu             *chatMenu
	inspect          *signatureView
	editor           any
	review           string
	selection, tab   int
	selectedWork     string
	notes            bool
	editing, confirm bool
}

func (c *center) inputOwner() focusOwner {
	ch := c.chat
	o := focusOwner{chat: ch, run: c.task, editor: c.editor, review: c.action, selection: c.cursor, confirm: c.confirm, tab: c.tab}
	if ch != nil {
		o.menu, o.inspect, o.run, o.editing = ch.menu, ch.inspect, ch.run, ch.editing
		if m := ch.menu; m != nil {
			o.selection, o.tab = m.index, m.tab
			o.review = m.query
			if v := m.manager; v != nil {
				o.review = v.review.Text()
				o.editor = v.pending
				o.editing = v.writing()
			}
			if b := m.tasks; b != nil {
				o.selectedWork, o.notes = b.shared.Goal, b.notes
				o.selection, o.review, o.editor = b.index, b.review, b.editor
				if f := b.browser; f != nil {
					o.selection, o.review, o.editor = f.cursor, f.page, f
				}
				if w := b.work; w != nil {
					o.selection, o.review = w.index, w.preview
					if b.editor == nil {
						o.editor = w
						if v := w.details; v != nil {
							o.editor = v
							o.confirm = v.removing
							o.selection = v.index
						}
					}
				}
				if n := b.nav; n != nil {
					o.editor = n
					o.selection = n.index
					o.review = n.id
					o.tab = n.goal
				}
				if b.picker != nil {
					o.run = b.picker.task
					o.selection = b.picker.cursor
				}
			}
		}
	}
	return o
}

type focusControl struct {
	owner   focusOwner
	x, y, n int
	action  string
}

func (c *center) control(x, y int, label, action string) {
	c.controls = append(c.controls, focusControl{c.inputOwner(), x, y, uniseg.StringWidth(label), action})
}
func (c *center) controlsRow(put func(int, tcell.Style, string), x, y, width int, items ...string) {
	var row strings.Builder
	for i := 0; i+1 < len(items); i += 2 {
		label, action := items[i], items[i+1]
		offset := uniseg.StringWidth(row.String())
		if offset > 0 {
			offset += 2
		}
		if offset+uniseg.StringWidth(label) > width {
			continue
		}
		if action == "" {
			continue
		}
		if row.Len() > 0 {
			row.WriteString("  ")
		}
		row.WriteString(label)
		c.control(x+offset, y, label, action)
	}
	put(y, tcell.StyleDefault.Underline(true), row.String())
}

func (c *center) partnerFooter(put func(int, tcell.Style, string), x, y, width int, style tcell.Style, footer string) {
	ch := c.chat
	d := ch.direct
	if d == nil {
		if ch.editing && ch.menu == nil && ch.run == nil && !ch.reset {
			c.controlsRow(put, x, y, width, "Enter send", "Enter", "/ commands", "commands", "Esc normal", "Esc", "Ctrl-J newline", "newline")
			return
		}
		put(y, style, footer)
		return
	}
	if ch.menu != nil || ch.inspect != nil {
		if !ch.panelTabsAvailable() {
			put(y, style, " ")
			return
		}
		if review := ch.pendingReview(); review != "" {
			c.controlsRow(put, x, y, width, "Review request", "focusReview", "Write in Chat", "write", "← Chat", "chat")
			return
		}
		c.controlsRow(put, x, y, width, "Write in Chat", "write", "← Chat", "chat")
		return
	}
	if action := ch.pendingReview(); action != "" {
		label := map[string]string{"answer": "? Answer question", "login": "! /login · /retry", "reply": "? Actor question · /reply"}[action]
		if !ch.editing || ch.previewQuestion() {
			label += " · Enter"
		}
		if ch.editing && !ch.previewQuestion() && len(label)+13 <= width {
			label += " · Esc Enter"
		}
		put(y, tcell.StyleDefault.Reverse(true).Bold(true), label)
		c.control(x, y, label, "review:"+action)
		return
	}
	if !ch.editing {
		c.controlsRow(put, x, y, width, "c Copy", "c", "/ commands", "commands", "Space panes", "pick", "↑", "Up", "↓", "Down")
		return
	}
	if ch.scroll < ch.bottom && ch.run == nil && len(d.batch.parts) == 0 {
		c.controlsRow(put, x, y, width, "↓ Latest", "latest", "/ commands", "commands")
		return
	}
	if len(d.batch.parts) > 0 || d.session.Pending() > 0 || ch.run != nil {
		// Keep the worker's status visible after the controls, never interactive.
		var controls []string
		empty := ch.draft.GetTextLength() == 0
		if empty && len(d.batch.parts) > 0 {
			label := "Enter now"
			if ch.run != nil && d.session.Connection != "Claude" {
				label = "Enter now · steer"
			}
			controls = append(controls, label, "Enter")
		} else if ch.run != nil && !(empty && d.session.Pending() > 0) {
			controls = append(controls, "Enter queue", "Enter")
		}
		if empty && (d.session.Pending() > 0 || len(d.batch.parts) > 0) {
			controls = append(controls, "↑ recall", "Up")
		}
		if ch.run != nil {
			controls = append(controls, "Ctrl-C stop", "stop")
		} else if !empty {
			controls = append(controls, "Enter add", "Enter")
		}
		controls = append(controls, "/ commands", "commands")
		c.controlsRow(put, x, y, width, controls...)
		return
	}
	if d.releaseNotice != "" && time.Now().Before(d.noticeUntil) && ch.draft.GetTextLength() == 0 && width >= 40 {
		c.controlsRow(put, x, y, width, "Enter send", "Enter", "/ commands", "commands", "Versions", "versions")
		return
	}
	c.controlsRow(put, x, y, width, "Enter send", "Enter", "/ commands", "commands", "Ctrl-J newline", "newline")
}

func (a *terminalApp) clickControl(x, y int) bool {
	c := a.active
	ch := c.chat
	for _, b := range c.controls {
		if b.y != y || x < b.x || x >= b.x+b.n {
			continue
		}
		c.controls = nil
		if c.pasting || a.native || a.discardPaste || b.owner != c.inputOwner() {
			return true
		}
		action := b.action
		if key, ok := strings.CutPrefix(action, "folders:"); ok {
			if ch != nil && ch.direct != nil && ch.direct.taskTab != nil && ch.panelTabsAvailable() {
				if ch.menu == nil {
					a.focusPane(sidePane)
				}
				if ch.menu != nil && ch.menu.tasks == ch.direct.taskTab {
					ch.menu.tasks.openFolders(ch.direct, key)
				}
			}
			return true
		}
		if name, ok := strings.CutPrefix(action, "source:"); ok {
			if ch != nil && ch.menu != nil && ch.menu.providerIDs != nil {
				for i, src := range ch.menu.sources {
					if i != ch.menu.tab && name == src.String() {
						ch.loadCatalog(i)
						break
					}
				}
			}
			return true
		}
		if review, ok := strings.CutPrefix(action, "review:"); ok {
			if ch != nil && ch.menu == nil && ch.inspect == nil && ch.pendingReview() == review {
				c.harnessCommand(review, ch.editing)
			}
			return true
		}
		if ch != nil && ch.dialog().title != "" {
			return true
		}
		switch action {
		case "write", "chat":
			ch.focusChat(action == "write")
		case "commands":
			if ch.menu == nil && ch.inspect == nil {
				ch.openCommands()
			}
		case "pick":
			a.workspace.picking = true
			a.workspace.candidate = a.pane()
			a.workspace.above = a.pane()
		case "checkPlans":
			ch.reviewPlans()
		case "agentDetails":
			ch.direct.agentDetails = !ch.direct.agentDetails
		case "agentLatest":
			if v := ch.inspect; v != nil && v.live {
				v.scroll = 0
			} else if ch.direct.dock != nil {
				ch.direct.dock.scroll = 0
			}
		case "latest":
			ch.direct.follow = true
			ch.scroll = ch.bottom
		case "stop":
			if ch.run != nil {
				c.chatKey("x")
			}
		case "focusReview":
			if name := ch.pendingReview(); name != "" && ch.panelTabsAvailable() {
				menu, inspector := ch.menu, ch.inspect
				ch.focusChat(false)
				c.harnessCommand(name, false)
				if v := ch.inspect; v != nil {
					v.priorMenu, v.priorInspector = menu, inspector
				} else {
					ch.menu, ch.inspect = menu, inspector
				}
			}
		case "showNotes":
			if ch.menu == nil && ch.direct.taskTab != nil && ch.panelTabsAvailable() {
				a.focusPane(sidePane)
				if ch.menu != nil && ch.menu.tasks == ch.direct.taskTab && !ch.menu.tasks.notes {
					a.input(tcell.NewEventKey(tcell.KeyRune, 'P', 0))
				}
			}
		case "nativeCopy":
			a.startNativeCopy()
		case "chats":
			c.openChats("")
		case "focusFolders":
			a.focusPane(sidePane)
		case "focusBoard":
			c.selectPanel(boardTab)
		case "hide":
			if ch.menu != nil && ch.menu.tasks != nil {
				ch.closeTasks()
			}
			c.toggleInspector()
		case "personal":
			if ch.menu == nil && ch.inspect == nil {
				c.openManager(ch.editing, "")
			}
		case "versions":
			if ch.menu == nil && ch.inspect == nil {
				c.reviewVersions("versions", ch.editing)
			}
		default:
			var k *tcell.EventKey
			if key, ok := map[string]tcell.Key{"Enter": tcell.KeyEnter, "Esc": tcell.KeyEscape, "Up": tcell.KeyUp, "Down": tcell.KeyDown, "newline": tcell.KeyCtrlJ, "Tab": tcell.KeyTab}[action]; ok {
				k = tcell.NewEventKey(key, 0, 0)
			} else if len(action) == 1 {
				k = tcell.NewEventKey(tcell.KeyRune, rune(action[0]), 0)
			}
			if k != nil {
				a.clickedExit = a.input(k)
			}
		}
		return true
	}
	return false
}
