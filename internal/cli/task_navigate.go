package cli

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func (o *workOutline) cancelReview() { o.review = ""; o.binding = false }

func (o *workOutline) leave() {
	o.focus = false
	o.cancelReview()
	o.notice = ""
	o.pressed = false
	if o.origin.ID != "" {
		o.returnToOrigin()
	}
}

// Visits to independent roots preserve the existing terminal, including a
// running turn or draft. Only switching within one checkout hands off a lease.
func (a *terminalApp) chooseTask(confirm bool, fresh bool) bool {
	ch := a.partner.chat
	o := ch.direct.outline
	id := o.selected()
	n := o.tree.Node(id)
	stamp := o.review
	o.cancelReview()
	if !confirm && o.jump() {
		return false
	}
	switch {
	case id == "":
		o.notice = "Select a task first"
		return false
	case id == o.active:
		o.leave()
		return false
	case o.stale:
		o.notice = "Workspace changed · /tasks"
		return false
	case n.Closed:
		o.notice = "Closed · reopen in /tasks"
		return false
	case confirm && (stamp == "" || stamp != o.tree.Stamp(id)):
		o.notice = "Task changed · select again"
		return false
	}
	if o.store != nil {
		o.workers = o.store.Workers(o.tree)
	}
	if worker, held := o.workers[n.Root()]; held && (o.active == "" || worker.ID != o.active) {
		if worker.ID == id && o.store != nil && o.window.follow(o.store, o.tree, id) {
			o.leave()
			return false
		}
		o.notice = o.workerHint(n)
		return false
	}
	separate := o.window.session != "" && n.Root() != o.tree.Node(o.active).Root()
	if !separate && (len(a.dock.tabs) > 0 || !ch.canLeaveTask()) {
		o.notice = "Finish work, drafts and tabs first"
		return false
	}
	if !confirm {
		if _, h := a.frame.Size(); h < 13 {
			o.notice = "Resize to 13 rows to open"
			return false
		}
		o.scroll = 0
		o.review = o.tree.Stamp(id)
		return false
	}
	if separate {
		o.pressed = false
		if err := o.window.open(stamp, fresh); err != nil {
			o.notice = "Cannot open window · /tasks"
			return false
		}
		o.leave()
		o.scan()
		return false
	}
	o.target, o.fresh, o.visit = stamp, fresh, o.active == ""
	return true
}

func (v *treeView) workerHint(n direct.TaskNode) string {
	w := v.workers[n.Root()]
	switch {
	case w.ID == "":
		return "Workspace held · owner unknown"
	case w.ID != n.ID:
		return "First open: " + v.tree.Node(w.ID).Label()
	case w.Window != "":
		win, _, _ := strings.Cut(w.Window, "%")
		return "Already open · window " + win
	default:
		return "Already open · manager windows"
	}
}

// Never consume a modal review, pasted input, a drag or foreground shell keys.
func (a *terminalApp) outlineInput(event tcell.Event) (handled, exit bool) {
	if a.partner == nil || a.active != a.partner {
		return false, false
	}
	c := a.partner
	ch := c.chat
	o := ch.direct.outline
	if o == nil || a.native || a.discardPaste || c.pasting || a.workspace.picking || a.mouse.down || a.dock.focus || a.dock.pasting || a.dock.dragging || a.dock.review != nil || a.dock.closing {
		return false, false
	}
	w, h := a.frame.Size()
	width := c.workWidth(w)
	if width == 0 || h < 11 {
		o.leave()
		if k, ok := event.(*tcell.EventKey); ok && k.Key() == tcell.KeyCtrlT && w >= 38 && h >= 12 && ch.menu == nil && ch.inspect == nil && ch.dialog().title == "" && ch.pendingReview() == "" {
			return true, c.openTaskTree()
		}
		return false, false
	}
	if ch.menu != nil || ch.inspect != nil {
		// Allow a deliberate click or Ctrl-T from a read-only inspector. Do not
		// take focus away from an editor, command picker or access review.
		take := false
		switch ev := event.(type) {
		case *tcell.EventKey:
			take = ev.Key() == tcell.KeyCtrlT
		case *tcell.EventMouse:
			x, _ := ev.Position()
			take = x < width && ev.Buttons() == tcell.Button1
		}
		if !take || !ch.panelTabsAvailable() {
			return false, false
		}
		ch.focusChat(true)
	}
	back := func() {
		if o.window.focus(o.window.back) != nil {
			o.notice = "Previous window closed"
			return
		}
		o.leave()
	}
	switch ev := event.(type) {
	case *tcell.EventResize:
		o.pressed = false
		o.leave()
		return false, false
	case *tcell.EventPaste:
		if o.focus {
			a.discardPaste = ev.Start()
			return true, false
		}
	case *tcell.EventMouse:
		if o.pressed {
			o.pressed = ev.Buttons() == tcell.Button1
			return true, false
		}
		x, y := ev.Position()
		if o.focus && y < h {
			p, split := c.panel(w)
			left, span := c.contentBounds(w)
			if split {
				left, span = p.right, p.panelWidth
			}
			if x >= left && x < left+span {
				switch ev.Buttons() {
				case tcell.WheelDown:
					o.scroll += 3
				case tcell.WheelUp:
					o.scroll = max(0, o.scroll-3)
				case tcell.Button1:
					o.pressed = true
					if y == h-2 {
						switch {
						case o.binding:
							if x-left < 6 {
								return true, a.bindTask(true)
							}
							o.leave()
						case o.canBind && o.review != "" && x-left >= 20 && x-left < 31:
							return true, a.bindTask(false)
						case x-left < 6 && o.review != "":
							return true, a.chooseTask(true, false)
						case x-left < 10 && o.review == "":
							return true, a.chooseTask(false, false)
						case x-left >= 10 && x-left < 17 && o.review != "":
							return true, a.chooseTask(true, true)
						default:
							o.leave()
						}
					} else if o.review == "" {
						o.leave()
					}
				}
				return true, false
			}
		}
		if x >= width || y >= h {
			if ev.Buttons() == tcell.Button1 {
				o.leave()
			}
			return false, false
		}
		switch ev.Buttons() {
		case tcell.WheelDown, tcell.WheelUp:
			o.focus = true
			o.cancelReview()
			o.notice = ""
			delta := 1
			if ev.Buttons() == tcell.WheelUp {
				delta = -1
			}
			o.move(o.cursor + delta)
		case tcell.Button1:
			o.pressed = true
			o.focus = true
			o.cancelReview()
			o.notice = ""
			if y == 0 && o.origin.ID != "" {
				o.returnToOrigin()
				return true, false
			}
			if y == 1 && o.window.back != "" {
				back()
				return true, false
			}
			if y >= 2 && y < h-3 && o.clickRow(o.top+y-2, x-2, width-3) {
				return true, a.chooseTask(false, false)
			}
		}
		return true, false
	case *tcell.EventKey:
		o.pressed = false
		if ev.Key() == tcell.KeyCtrlT || !o.focus && (ev.Modifiers() == tcell.ModAlt && direction(ev) == "Left" || !ch.editing && ev.Modifiers() == 0 && (ev.Key() == tcell.KeyLeft || ev.Rune() == 'h')) {
			if o.focus {
				o.leave()
			} else {
				o.focus = true
				o.notice = ""
				o.scan()
			}
			return true, false
		}
		if !o.focus {
			return false, false
		}
		key := ev.Name()
		if ev.Key() == tcell.KeyRune {
			key = string(ev.Rune())
		}
		if ev.Key() == tcell.KeyCtrlC {
			o.leave()
			return false, false
		}
		if ev.Key() == tcell.KeyEscape || key == "q" || ev.Modifiers() == tcell.ModAlt && direction(ev) == "Right" {
			o.leave()
			return true, false
		}
		if o.review != "" {
			if key == "PgDn" {
				o.scroll += max(1, h-10)
			} else if key == "PgUp" {
				o.scroll = max(0, o.scroll-max(1, h-10))
			}
			if o.binding {
				if key == "y" {
					return true, a.bindTask(true)
				}
				return true, false
			}
			if key == "b" && o.canBind {
				return true, a.bindTask(false)
			}
			if key == "y" || key == "f" {
				return true, a.chooseTask(true, key == "f")
			}
			return true, false
		}
		if !o.stale {
			o.notice = ""
		}
		switch {
		case key == "r":
			o.scan()
		case key == "b" && o.canBind:
			a.chooseTask(false, false)
			if o.review != "" {
				return true, a.bindTask(false)
			}
		case key == "b" && o.window.back != "":
			back()
		case key == "Enter":
			return true, a.chooseTask(false, false)
		case key == "PgDn":
			o.scroll += max(1, h-10)
		case key == "PgUp":
			o.scroll = max(0, o.scroll-max(1, h-10))
		case o.cursor < 0 && (key == "Down" || key == "Up" || key == "j" || key == "k"):
			o.move(0)
		default:
			o.navigate(key)
		}
		return true, false
	}
	return false, false
}
