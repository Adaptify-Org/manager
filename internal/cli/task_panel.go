package cli

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"manager/internal/direct"
)

// A task terminal has one conversation. The tree is local navigation, not
// another conversation, an event feed, or permission to change that binding.
type workOutline struct {
	treeView
	canBind, binding bool
	bound            *taskBinding
	review           string // exact subtree pending Live Bash confirmation
	hidden           bool
	active           string // empty in a direct chat: selecting a row never binds Bash
	target           string
	visit            bool // suspend while browsing a different root
	standalone       bool // started from the launch folder rather than a tree child
	returnTree       bool // explicit /tasks, not /quit
	focus, stale     bool
	pressed          bool // ignore drags from a row into an access button
	pending          chan outlineSnapshot
	again            bool
}

type outlineSnapshot struct {
	workers map[string]direct.TaskWorker
	tree    direct.TaskTree
	err     error
}

// Resolve the real lease before drawing the first frame. currentTaskWindow
// has to be captured in the launch folder, before entering the checkout.
func (d *harnessView) attachPersonalTask(window taskWindow) error {
	store, id := d.session.TaskLocation(window.address())
	if store == nil {
		return nil
	}
	tree, err := store.Load()
	if err != nil {
		return err
	}
	if tree.Node(id).ID == "" {
		return errors.New("task unavailable")
	}
	o := newWorkOutline(store, tree, id)
	o.window = window
	o.workers = store.Workers(tree)
	o.standalone = true
	d.outline = o
	return nil
}

func newWorkOutline(store *direct.TreeStore, tree direct.TaskTree, id string) *workOutline {
	v := &workOutline{treeView: treeView{store: store, folded: make(map[string]bool)}, active: id}
	v.show(tree, id)
	return v
}

// Set up navigation after restoring the chat's own Board and layout. Never
// import a directory's private tasks into an Actor or another workspace.
func (d *harnessView) attachTaskTree() {
	s := d.session
	if d.outline != nil || d.actorLease != nil || s.Owned() || s.ID == "ephemeral" || s.Mode == "Private Git copy" || s.TaskLabel != "" {
		return
	}
	store, err := direct.OpenTree()
	if err != nil {
		return
	}
	d.outline = newWorkOutline(store, direct.TaskTree{}, "")
	d.outline.window = currentTaskWindow()
	// No implicit assignment or transfer through task navigation.
	d.outline.scan()
}

// Coalesce tool completions. No disk reads on paint, typing, or token
// events. An already-running scan can be superseded but cannot overtake one.
func (v *workOutline) scan() {
	if v == nil || v.store == nil {
		return
	}
	if v.pending != nil {
		v.again = true
		return
	}
	ch := make(chan outlineSnapshot, 1)
	v.pending = ch
	go func(s *direct.TreeStore) {
		t, err := s.Load()
		ch <- outlineSnapshot{tree: t, err: err, workers: s.Workers(t)}
	}(v.store)
}
func (v *workOutline) accept(s outlineSnapshot) {
	v.pending = nil
	if v.again {
		v.again = false
		v.scan()
	}
	v.workers = s.workers
	id, link := v.selected(), v.link()
	if s.err != nil || v.active != "" && !v.tree.Node(v.active).SameEntry(s.tree.Node(v.active)) {
		v.cancelReview()
		v.stale = true
		v.notice = "Workspace changed · /tasks"
		return
	}
	v.stale = false
	missing := id != "" && !v.tree.Node(id).SameEntry(s.tree.Node(id))
	if v.review != "" && (missing || s.tree.Stamp(id) != v.review) {
		v.cancelReview()
		v.notice = "Task changed · select again"
	}
	if missing {
		// Never let Enter open a neighboring row after a deletion.
		id = v.active
		v.notice = "Selection changed · select again"
	} else if v.notice == "Workspace changed · /tasks" {
		v.notice = ""
	}
	// A direct chat has no active task to fall back to. Leave it unselected
	// across scans until the person moves explicitly.
	clear := v.active == "" && (missing || v.cursor < 0)
	scroll := v.scroll
	v.show(s.tree, id)
	if !missing && link != "" {
		// Refresh keeps shortcuts distinct from their sources. If the link
		// disappears, Enter must not open the source in its place.
		clear = true
		for i, row := range v.rows {
			if row.id == id && row.link == link {
				v.cursor, clear = i, false
				break
			}
		}
		if clear {
			v.notice = "Shortcut changed · select again"
		}
	}
	if !missing {
		v.scroll = scroll
	}
	if clear && len(v.rows) > 0 {
		v.cursor = -1
	}
	if len(v.rows) == 0 {
		v.focus = false
	}
}

func (v *treeView) clickRow(i, x, width int) bool {
	if i < 0 || i >= len(v.rows) {
		return false
	}
	v.move(i)
	r := v.rows[i]
	if !r.branch {
		return true
	}
	prefix := outlinePrefix(r.more, true, v.folded[r.id], width-10)
	if x == utf8.RuneCountInString(prefix)-2 {
		if v.folded[r.id] {
			v.navigate("Right")
		} else {
			v.navigate("Left")
		}
		return false
	}
	return true
}

// The launcher and the partner show exactly the same tree. A strong active
// label is the work bound to Bash. Reverse video is the navigation cursor.
func (v *treeView) drawOutline(s tcell.Screen, width, rows, y int, focus bool, active string, accent tcell.Style) {
	normal := tcell.StyleDefault
	quiet := normal.Dim(true)
	heading := quiet
	if focus {
		heading = accent
	}
	title := "╭ Tasks"
	if v.origin.ID != "" {
		title += "  ← Back"
	}
	line(s, 0, y, width, heading, title)
	v.top = max(0, min(max(0, len(v.rows)-rows), max(v.cursor-rows+1, min(v.cursor, v.top))))
	for offset := 0; offset < rows; offset++ {
		row := y + 2 + offset
		line(s, 0, row, 1, quiet, "│")
		i := offset + v.top
		if i >= len(v.rows) {
			continue
		}
		r := v.rows[i]
		n := v.tree.Node(r.id)
		prefix := outlinePrefix(r.more, r.branch, v.folded[r.id], width-13)
		if r.link != "" {
			target := v.tree.Node(r.link)
			label := "Unavailable task"
			style := quiet
			if target.ID != "" {
				label = target.Label()
				if target.Closed {
					label = "✓ " + label
				}
				style = accent
			}
			if i == v.cursor && focus {
				style = style.Bold(true).Reverse(true)
			}
			line(s, 2, row, width-3, style, prefix+"↗ "+label)
			continue
		}
		style := normal
		if n.Closed {
			style = quiet
		}
		if r.id == active {
			style = accent.Underline(true)
		}
		if i == v.cursor && focus {
			style = style.Bold(true).Reverse(true)
		}
		label := n.Label()
		if n.Closed {
			label = "✓ " + label
		}
		if n.Decision != "" || v.folded[r.id] && n.Waiting > 0 {
			label = "? " + label
		}
		badge := ""
		if r.id == active {
			badge = "here"
			if w := v.workers[n.Root()]; w.ID == r.id && w.Working {
				badge = "busy · here"
			}
		} else if w, ok := v.workers[n.Root()]; ok {
			switch {
			case w.Focus == r.id && w.Working && w.ID == n.Parent:
				badge = "by parent"
				style = style.Bold(true)
			case w.ID == r.id:
				badge = "idle"
				if w.Working {
					badge = "busy"
				}
				if width >= 38 {
					badge += " · " + runewidth.Truncate(w.Model, min(16, width/3), "…")
				}
			case w.ID == "" && r.id == n.Root():
				badge = "held"
			case v.folded[r.id] && strings.HasPrefix(w.ID, r.id+"/"):
				badge = "open"
			}
		}
		room := width - 3
		if badge != "" {
			span := runewidth.StringWidth(badge)
			room -= span + 1
			line(s, width-1-span, row, span, accent, badge)
		}
		line(s, 2, row, room, style, prefix+label)
	}
	line(s, 0, y+1, 1, quiet, "│")
	if len(v.rows) > rows {
		note := fmt.Sprintf("%d–%d / %d", v.top+1, min(len(v.rows), v.top+rows), len(v.rows))
		line(s, width-2-utf8.RuneCountInString(note), y, utf8.RuneCountInString(note), quiet, note)
	}
}

func (o *workOutline) visible() bool {
	return o != nil && (o.active != "" || len(o.rows) != 0 || o.tree.Unavailable != 0 || o.stale)
}

// A task outline shares the terminal with chat and the ordinary inspector.
// Keep enough room for both at their minimum, then shrink to two columns.
const threeColumns = 108

// Give the conversation the first few extra columns, not just the tree.
func treeColumns(w int) int { return min(52, w-80, max(40, w-87)) }

func (c *center) workWidth(w int) int {
	ch := c.chat
	if w < 78 || ch == nil || ch.direct == nil || !ch.direct.outline.visible() || ch.diff != nil || ch.reset || ch.mustChoose || ch.previewQuestion() || ch.pendingReview() != "" || ch.inspect != nil && !ch.inspect.live {
		return 0
	}
	if w >= threeColumns {
		return treeColumns(w)
	}
	if ch.menu != nil || ch.inspect != nil {
		return 0
	}
	return min(52, w*2/5, w-44)
}
func (v *workOutline) draw(s tcell.Screen, width, h int, accent tcell.Style) {
	rows := max(1, h-5)
	v.drawOutline(s, width, rows, 0, v.focus, v.active, accent)
	style := tcell.StyleDefault.Dim(true)
	binding := "● Direct chat · no task"
	if v.active != "" {
		binding = "● " + v.tree.Node(v.active).Label()
		if v.window.back != "" {
			binding = "← b Back · " + v.tree.Node(v.active).Label()
		}
	}
	line(s, 2, 1, width-3, accent, binding)
	hint := "Ctrl-T  navigate · /tasks"
	if v.canBind {
		hint = "Ctrl-T  navigate · b bind to task"
	}
	if v.focus {
		hint = "←→ fold · Enter open · Esc back"
		if v.canBind {
			hint = "Enter open · b bind · Esc"
		}
		if v.origin.ID != "" {
			hint = "⌫ back · Enter open · Esc"
		}
		if v.link() != "" {
			hint = "Enter reveal · ← source · Esc"
		}
	}
	item := v.tree.Node(v.active)
	if v.focus {
		item = v.preview()
	}
	detail := ""
	if v.active == "" {
		detail = "No task agents open"
	}
	for _, w := range v.workers {
		if w.ID == "" {
			detail = "Workspace held · owner unknown"
		} else {
			detail = ""
			break
		}
	}
	if item.Decision != "" {
		detail = "? " + item.Decision
	} else if item.Waiting > 0 {
		detail = fmt.Sprintf("%d pending below", item.Waiting)
	} else if v.tree.Unavailable > 0 {
		detail = "Workspace unavailable · /tasks"
	}
	if w := v.workers[item.Root()]; w.Working && w.Focus != "" {
		if w.ID == item.ID {
			detail = "Working on: " + v.tree.Node(w.Focus).Label()
		}
		if w.Focus == item.ID {
			detail = "By parent · " + w.Model
		}
	}
	if v.notice != "" {
		detail = v.notice
	}
	if detail != "" {
		line(s, 2, h-3, width-3, accent, detail)
	}
	line(s, 0, h-2, 1, style, "╰")
	line(s, 2, h-2, width-3, style, hint)
}

func (c *center) openTaskTree() bool {
	ch := c.chat
	if !ch.canLeaveTask() {
		c.notice = "Finish work and drafts and close terminal tabs first"
		return false
	}
	o := ch.direct.outline
	if o.active == "" && o.window.session != "" {
		if err := o.window.open("", false); err != nil {
			c.notice = "Cannot open task tree · manager tasks"
		}
		return false
	}
	o.visit = o.active == ""
	o.returnTree = true
	return true
}

func (ch *centerChat) canLeaveTask() bool {
	d := ch.direct
	return ch.menu == nil && ch.inspect == nil && !ch.reset && ch.diff == nil && !ch.mustChoose && ch.restartReady() == nil && ch.clearBlocker() == "" && (d.dockView == nil || len(d.dockView.tabs) == 0) && len(d.workDrafts) == 0
}
