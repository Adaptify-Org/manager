package cli

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

// The left rail is for finding a conversation. Selecting one previews its
// associations in the Board; it never replaces the conversation on click.
const chatsWidth = 24

type chatLocation struct {
	id, directory              string
	current, open, known, busy bool
	saved                      time.Time
}

func (r chatLocation) title() string {
	if r.current {
		return "This chat"
	}
	id := r.id[:min(8, len(r.id))]
	if !r.open {
		return id + " · " + r.saved.Local().Format("01-02 15:04")
	}
	if r.busy {
		return id + " · in turn"
	}
	if r.known {
		return id + " · open"
	}
	return id + " · turn unknown"
}

func (m *taskMenu) chatLocations(d *harnessView) []chatLocation {
	here := d.workspace.root.dir
	rows := []chatLocation{{id: d.session.ID, directory: here, current: true, open: true}}
	seen := map[string]bool{d.session.ID: true}
	for _, g := range d.launchGroups() {
		for _, p := range g.chats {
			if !seen[p.ID] {
				seen[p.ID] = true
				rows = append(rows, chatLocation{id: p.ID, directory: g.dir, open: true, known: p.TurnKnown, busy: p.InTurn})
			}
		}
	}
	for _, r := range d.recents {
		if !seen[r.ID] {
			rows = append(rows, chatLocation{id: r.ID, directory: here, saved: r.Updated})
		}
	}
	return rows
}

type chatNavigator struct {
	id                 string
	rows               []chatLocation
	index, first, goal int
	goals              []direct.WorkRef
	hits               map[int]int
}

func (n *chatNavigator) selectRow(m *taskMenu, d *harnessView, i int) {
	n.index = max(0, min(i, len(n.rows)-1))
	n.id = n.rows[n.index].id
	n.goal = 0
	n.goals = m.chatGoals(d, n.id)
}

func (ch *centerChat) canBrowseChats() bool {
	if ch.menu == nil || ch.menu.tasks == nil {
		return ch.panelTabsAvailable()
	}
	m := ch.menu.tasks
	if m.editor != nil || m.review != "" || m.picker != nil {
		return false
	}
	w := m.work
	return w == nil || w.ref.Valid() && w.preview == "" && w.mode == "" && w.details == nil
}

func (c *center) openChats(id string) {
	ch := c.chat
	d := ch.direct
	if !d.privateWork() || !ch.canBrowseChats() || ch.pendingReview() != "" || ch.inspect != nil {
		c.notice = "Use Chats in a saved personal chat"
		return
	}
	if ch.menu == nil {
		if d.taskTab == nil {
			c.openTasks()
		} else {
			ch.menu = &chatMenu{wasEditing: ch.editing, tasks: d.taskTab}
			ch.editing = false
		}
	}
	if ch.menu == nil || ch.menu.tasks == nil {
		return
	}
	m := ch.menu.tasks
	d.loadLinks()
	m.browser = nil
	m.work = nil
	m.scroll = 0
	m.notice = ""
	n := &chatNavigator{rows: m.chatLocations(d)}
	m.nav = n
	i := slices.IndexFunc(n.rows, func(r chatLocation) bool { return r.id == id })
	if id != "" && i < 0 {
		m.notice = "Chat closed · refresh"
	}
	n.selectRow(m, d, i)
	if m.live.link == nil {
		m.refreshWorkspace(d)
	}
}

func (c *center) chatsKey(k *tcell.EventKey) {
	ch := c.chat
	d := ch.direct
	m := ch.menu.tasks
	n := m.nav
	key := k.Name()
	if k.Key() == tcell.KeyRune {
		key = string(k.Rune())
	}
	switch key {
	case "Esc", "q":
		m.nav = nil
	case "s":
		d.hideChats = !d.hideChats
	case "R":
		d.loadLinks()
		n.rows = m.chatLocations(d)
		n.selectRow(m, d, slices.IndexFunc(n.rows, func(r chatLocation) bool { return r.id == n.id }))
	case "j", "Down":
		n.selectRow(m, d, n.index+1)
	case "k", "Up":
		n.selectRow(m, d, n.index-1)
	case "Left", "h":
		n.goal = max(0, n.goal-1)
	case "Right", "l":
		n.goal = max(0, min(n.goal+1, len(n.goals)-1))
	case "Enter":
		if len(n.goals) == 0 {
			m.notice = "No linked task · r resume"
			return
		}
		ref := n.goals[n.goal]
		d.loadLinks()
		if !slices.Contains(m.chatGoals(d, n.id), ref) {
			m.notice = "Link changed · R refresh"
			return
		}
		m.openLinked(d, ref)
	case "r":
		row := n.rows[n.index]
		if row.open && !row.current {
			m.notice = "Already open · use its terminal"
			return
		}
		if !row.current && !slices.ContainsFunc(d.recents, func(r direct.RecentChat) bool { return r.ID == row.id }) {
			m.notice = "Chat unavailable · R refresh"
			return
		}
		c.resumeCard(direct.TaskCard{Session: n.id})
	}
}

func (c *center) clickChats(y int) {
	m := c.chat.menu.tasks
	n := m.nav
	if i, ok := n.hits[y]; ok {
		n.selectRow(m, c.chat.direct, i)
	}
}

func (c *center) drawChats(put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	d := c.chat.direct
	m := d.taskTab
	n := m.nav
	// Freeze the IDs shown in a picker. Populate a just-opened /chats once
	// after the initial metadata scan; later changes require an explicit R.
	if len(n.rows) == 1 && len(d.recents)+len(d.localSessions) > 1 {
		n.rows = m.chatLocations(d)
		n.selectRow(m, d, 0)
	}
	put(1, accent, "Chats · private")
	hint := "Open + recent · /sessions for titles"
	if d.linksErr != nil {
		hint = "Private links unavailable"
	}
	if d.recentsErr != nil {
		hint = "Recent chats unavailable"
	}
	if m.notice != "" {
		hint = m.notice
	}
	put(2, warning, hint)
	// In the three-column layout the list is already on the left.
	// Let the Board preview how the selected chat relates to the work.
	if h >= 16 && d.railVisible {
		c.drawChatTasks(put, accent, x, width, h)
		return
	}
	height := max(1, h-10)
	n.first = max(0, min(n.first, n.index, len(n.rows)-height), n.index-height+1)
	n.hits = map[int]int{}
	for i := n.first; i < min(len(n.rows), n.first+height); i++ {
		row := n.rows[i]
		style := tcell.StyleDefault
		mark := "  "
		if i == n.index {
			style = accent.Reverse(true)
			mark = "› "
		}
		y := 3 + i - n.first
		n.hits[y] = i
		put(y, style, mark+row.title()+" · "+folderLabel(filepath.Base(row.directory)))
	}
	row := n.rows[n.index]
	put(h-7, accent, folderLabel(row.directory))
	put(h-6, tcell.StyleDefault, row.id)
	if len(n.goals) > 0 {
		ref := n.goals[n.goal]
		put(h-5, accent, fmt.Sprintf("Task %d/%d · #%s", n.goal+1, len(n.goals), ref.Goal))
		put(h-4, tcell.StyleDefault, m.goalTitle(ref))
		c.controlsRow(put, x, h-3, width, "Enter open task", "Enter", "←", "h", "→", "l")
	} else {
		put(h-5, tcell.StyleDefault.Dim(true), "No linked task on this Board")
	}
	resume := "r resume"
	if row.open && !row.current {
		resume = ""
		put(h-7, warning, "Other terminal · "+folderLabel(row.directory))
	}
	c.controlsRow(put, x, h-2, width, "Esc Board", "Esc", resume, "r", "s rail", "s", "↑", "Up", "↓", "Down", "R", "R")
}

func (c *center) drawChatRail(s tcell.Screen, accent tcell.Style, h int) {
	d := c.chat.direct
	m := d.taskTab
	put := func(y int, style tcell.Style, text string) { line(s, workspaceInset, y, chatsWidth, style, text) }
	m.chatHits = map[int]string{}
	put(1, accent, "Chats")
	line(s, workspaceInset+chatsWidth-6, 1, 6, tcell.StyleDefault.Underline(true), "Hide ×")
	y := 2
	last := ""
	recent := false
	rows := m.chatLocations(d)
	if n := m.nav; n != nil {
		// In the picker follow the selection, including older chats offscreen.
		first := max(0, n.index-max(1, (h-7)/3)+1)
		rows = n.rows[first:]
	}
	for _, row := range rows {
		if y >= h-3 {
			break
		}
		if !row.open && !recent {
			put(y, accent, "Recent · here")
			recent = true
			y++
		} else if row.open && (row.directory != last || row.current) {
			last = row.directory
			name := folderLabel(filepath.Base(last)) + "/"
			if last == "" {
				name = "Folder unknown"
			}
			put(y, accent, name)
			y++
		}
		if y >= h-3 {
			break
		}
		style := tcell.StyleDefault
		prefix := "  "
		if row.current {
			style = accent.Bold(true)
			prefix = "● "
		}
		if m.nav != nil && m.nav.id == row.id {
			prefix = "› "
			style = style.Reverse(true)
		}
		put(y, style, prefix+row.title())
		m.chatHits[y] = row.id
		y++
		if refs := m.chatGoals(d, row.id); len(refs) > 0 && y < h-3 {
			label := "  ↳ " + m.goalTitle(refs[0])
			if len(refs) > 1 {
				label = fmt.Sprintf("  ↳ %d linked tasks", len(refs))
			}
			put(y, accent, label)
			m.chatHits[y] = row.id
			y++
		}
	}
	put(h-2, accent.Underline(true), "Browse chats  /chats")
}

func (c *center) drawChatTasks(put func(int, tcell.Style, string), accent tcell.Style, x, width, h int) {
	d := c.chat.direct
	m := d.taskTab
	n := m.nav
	row := n.rows[n.index]
	n.hits = nil
	normal := tcell.StyleDefault
	put(3, accent, row.title())
	put(4, normal, row.id)
	put(5, normal, folderLabel(row.directory))
	resume := "r resume"
	if row.open && !row.current {
		resume = ""
		put(6, normal, "Open in another terminal")
	}
	if len(n.goals) == 0 {
		put(8, normal, "No linked task on this Board")
	} else {
		ref := n.goals[n.goal]
		put(8, accent, fmt.Sprintf("Task %d/%d · #%s", n.goal+1, len(n.goals), ref.Goal))
		text := m.goalTitle(ref) + "\n"
		for _, e := range slices.Backward(d.links.Entries) {
			if e.Work != ref || e.Session != row.id || e.Path != "" {
				continue
			}
			label := "chat bookmark"
			if e.Attempt != "" {
				label = d.attemptState(e)
			}
			if e.Turn > 0 {
				label = fmt.Sprintf("turn %d", e.Turn)
			}
			if len(e.Results) > 0 {
				label += " · " + shortResult(e.Results[len(e.Results)-1])
			}
			text += fmt.Sprintf("r%d · %s\n", e.Intent, label)
			if len(text) > 1024 {
				break
			}
		}
		for i, line := range wrapCenter(text, width) {
			if i+9 >= h-4 {
				break
			}
			put(9+i, normal, line)
		}
		c.controlsRow(put, x, h-4, width, "Enter open task", "Enter", "← task", "h", "task →", "l")
	}
	c.controlsRow(put, x, h-3, width, "↑ chat", "Up", "↓ chat", "Down", "s hide list", "s", "R refresh", "R")
	c.controlsRow(put, x, h-2, width, "Esc Board", "Esc", resume, "r")
}
