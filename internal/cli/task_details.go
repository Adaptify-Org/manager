package cli

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func (v *treeView) workerLabel(n direct.TaskNode) string {
	w, ok := v.workers[n.Root()]
	switch {
	case !ok:
		return "No agent open"
	case w.ID == "":
		return "Workspace held · owner unknown"
	case w.Working && w.Focus == n.ID && w.ID == n.Parent:
		return "By parent · " + w.Model
	case w.ID != n.ID:
		return "No agent here · shared with " + v.tree.Node(w.ID).Label()
	case w.Working:
		return "Working · " + w.Model
	default:
		return "Idle · " + w.Model
	}
}

// The reading pane belongs to the cursor. The chat heading and the 'here'
// marker always belong to the running shell, even during a switch review.
func (o *workOutline) details(put func(int, tcell.Style, string), accent tcell.Style, width, h int) {
	n := o.preview()
	normal := tcell.StyleDefault
	quiet := normal.Dim(true)
	heading, keys := "Task preview", "Enter open   Esc chat"
	if n.ID == o.active && n.ID != "" {
		heading = "Current task"
		keys = "Enter chat   Esc chat"
	}
	if w := o.workers[n.Root()]; w.ID == n.ID && n.ID != "" && n.ID != o.active && o.window.owns(w) {
		keys = "Enter live   Esc chat"
	}
	if o.link() != "" {
		heading, keys = "↗ Linked task · separate root", "Enter reveal   ← source   Esc chat"
	}
	if o.review != "" {
		heading = "Open Live Bash for this task?"
		if n.ChatOnly {
			heading = "Open chat only for this task?"
		}
		keys = "y open    f fresh   Esc cancel"
		if o.canBind {
			keys = "y open    f fresh   b bind chat"
		}
		if o.binding {
			heading = "Bind this chat to this task?"
			keys = "y bind    Esc cancel"
		}
	}
	put(1, accent, heading)
	if n.ID == "" {
		if o.link() != "" {
			put(3, normal, "Linked task unavailable · ← source")
		} else {
			put(3, normal, "Select a task with ↑ or ↓")
		}
		return
	}
	put(2, normal.Bold(true), n.Label())
	start := 7
	text := n.Text
	if o.review != "" {
		text = "Bash as you · files + network. Sending may cost money and shares task, ancestors, child labels, decisions and prior changes. No automatic turn."
		if n.ChatOnly {
			text = "Chat only · no Bash or automatic file context. No automatic turn."
		}
		if n.Folder {
			text = "Original folder · not isolated. " + text
		}
		status := "Your current chat stays open."
		if o.window.session == "" {
			status = "Current chat will be saved and closed."
		}
		if o.active != "" && o.tree.Node(o.active).Root() == n.Root() {
			status = "Ends this chat · shared checkout."
		}
		if o.binding {
			status = "Live Bash moves to this workspace."
			text = "Continue here with the same model, private history and Desk. Save the original and end that session. No files or other chats move. Undo and sharing reset. Bash runs as you with network access. No message is sent."
		}
		put(3, accent, status)
		start = 4
		if h >= 18 {
			put(4, normal, "Workspace · "+o.tree.Node(n.Root()).Label())
			start = 6
		}
		text += "\n\n" + n.Text
	} else {
		put(3, normal, "Workspace · "+o.tree.Node(n.Root()).Label())
		put(4, accent, o.workerLabel(n))
		if w := o.workers[n.Root()]; w.Working && w.Focus == n.ID && n.Parent == w.ID {
			put(5, quiet, "From: "+o.tree.Node(w.ID).Label())
		} else if w.ID == n.ID && w.Working && w.Focus != "" {
			put(5, quiet, "Working on: "+o.tree.Node(w.Focus).Label())
		} else if w.Window != "" {
			win, _, _ := strings.Cut(w.Window, "%")
			put(5, quiet, "Window · "+win)
		} else {
			put(5, quiet, n.Directory()+"/TASK.md")
		}
	}
	lines := wrapCenter(strings.ReplaceAll(text, "\t", "    "), width)
	page := max(1, h-start-3)
	o.scroll = min(o.scroll, max(0, len(lines)-page))
	for i, line := range lines[o.scroll:min(len(lines), o.scroll+page)] {
		put(start+i, normal, line)
	}
	if len(lines) > page {
		put(h-3, quiet, "PgUp/Dn · more")
	}
	if o.notice != "" {
		put(h-3, accent, o.notice)
	}
	put(h-2, accent.Underline(true), keys)
}
