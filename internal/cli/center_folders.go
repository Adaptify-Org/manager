package cli

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"golang.org/x/sys/unix"

	"manager/internal/direct"
)

// Private operator data. Kept out of board.View, cards, tools and prompts.
// One in-flight scan even across rapid tab changes and folder expansions.
type boardEnvironment struct {
	root    boardRoot
	view    *checkoutView
	pending chan checkoutView
	again   bool
}

func (d *harnessView) refreshCheckout() {
	w := d.workspace
	if w == nil || d.taskTab == nil {
		return
	}
	if w.pending != nil {
		w.again = true
		return
	}
	var dirs []string
	// A file review replaces the tree. Retain the single explicitly opened
	// parent in refreshes, never read a path from a persisted link.
	if pane := d.taskTab.work; pane != nil && pane.attach != nil && pane.attach.Path != "" && pane.attach.Code == "" {
		dirs = append(dirs, filepath.Dir(pane.attach.Path))
	}
	if f := d.taskTab.browser; f != nil && f.page == "F" {
		dirs = append(dirs, ".")
		for name := range f.expanded {
			dirs = append(dirs, name)
		}
	}
	out := make(chan checkoutView, 1)
	w.pending, w.again = out, false
	root, ctx := w.root, d.ctx
	go func() { out <- root.inspect(ctx, dirs) }()
}

type launchGroup struct {
	dir   string
	chats []direct.SessionPresence
}

func (d *harnessView) launchGroups() []launchGroup {
	here := d.workspace.root.dir
	groups := []launchGroup{{dir: here}}
	byDir := map[string]int{here: 0}
	for _, row := range d.localSessions {
		if row.ID == d.session.ID {
			row.Directory = here
		}
		i, ok := byDir[row.Directory]
		if !ok {
			i = len(groups)
			groups = append(groups, launchGroup{dir: row.Directory})
			byDir[row.Directory] = i
		}
		groups[i].chats = append(groups[i].chats, row)
	}
	slices.SortFunc(groups[1:], func(a, b launchGroup) int { return cmp.Compare(a.dir, b.dir) })
	return groups
}

func folderLabel(path string) string {
	if path == "" {
		return "Folder unknown"
	}
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, path)
}

func (v *checkoutView) summary(width int) string {
	if v == nil {
		return "Checking Git…"
	}
	if v.problem != "" {
		return v.problem
	}
	suffix := fmt.Sprintf(" · %d changed", v.total)
	branch := folderLabel(v.branch)
	if v.linked {
		branch = "worktree · " + branch
	}
	if width > 0 {
		branch = runewidth.Truncate(branch, max(4, width-runewidth.StringWidth(suffix)), "…")
	}
	return branch + suffix
}

func (m *taskMenu) folderSummary(ch *centerChat, b *boardCanvas) {
	d := ch.direct
	if d.workspace == nil || m.notes {
		return
	}
	groups := d.launchGroups()
	row := func(key, text string, style tcell.Style) {
		b.add("│ "+text, style)
		b.lines[len(b.lines)-1].folder = key
	}
	for i, g := range groups {
		if i == 3 {
			row("A", fmt.Sprintf("+ %d more · A activity", len(groups)-i), b.accent)
			break
		}
		label := "Folder unknown"
		if g.dir != "" {
			label = folderLabel(filepath.Base(g.dir)) + "/"
		}
		suffix := fmt.Sprintf(" · %d chats", len(g.chats))
		if len(g.chats) == 1 {
			suffix = " · 1 chat"
		}
		if i == 0 {
			if len(g.chats) == 0 {
				suffix = ""
			}
			suffix += " here"
			row("F", runewidth.Truncate(label, max(4, b.width-2-len(suffix)), "…")+suffix, b.accent.Bold(true))
			row("C", d.workspace.view.summary(b.width-2), tcell.StyleDefault)
			if v := d.workspace.view; v != nil && len(v.changes) > 0 {
				row("C", "↳ "+folderLabel(v.changes[0].path), tcell.StyleDefault.Dim(true))
			}
		} else {
			row("A", runewidth.Truncate(label, max(4, b.width-2-len(suffix)), "…")+suffix, tcell.StyleDefault)
		}
	}
}

// Browsing is passive. Only a separate review can save a private link.
// Keep the cursor independent from the shared goal and private drafts.
type folderBrowser struct {
	target                *workPane
	byPath                map[string][]direct.WorkEntry
	page                  string
	expanded              map[string]bool
	rows                  []folderRow
	cursor, first, height int
	chooseFolder          bool
	message               string
}
type folderRow struct {
	text, dir  string
	path, code string
	turn       int
	ref        direct.WorkRef
	style      tcell.Style
}

func (m *taskMenu) openFolders(d *harnessView, page string) {
	if d.workspace == nil {
		return
	}
	if m.browser == nil {
		m.browser = &folderBrowser{expanded: map[string]bool{}}
	}
	f := m.browser
	f.page, f.first, f.cursor, f.rows, f.message = page, 0, 0, nil, ""
	f.chooseFolder = page == "F"
	m.notice = ""
	if page == "F" {
		d.refreshCheckout()
	}
}

func (f *folderBrowser) move(n int) { f.cursor = max(0, min(len(f.rows)-1, f.cursor+n)) }

func (f *folderBrowser) toggle(d *harnessView) {
	if f.cursor >= len(f.rows) {
		return
	}
	name := f.rows[f.cursor].dir
	if name == "" {
		return
	}
	if f.expanded[name] {
		for dir := range f.expanded {
			if dir == name || strings.HasPrefix(dir, name+"/") {
				delete(f.expanded, dir)
			}
		}
	} else if len(f.expanded) >= 16 {
		f.message = "Collapse a folder first · 16 open"
		return
	} else {
		f.expanded[name] = true
		d.refreshCheckout()
	}
}

func (m *taskMenu) folderKey(ch *centerChat, key string) {
	d := ch.direct
	f := m.browser
	f.message = ""
	switch key {
	case "Esc", "q":
		m.work = f.target
		m.browser = nil
	case "F", "A", "C":
		m.openFolders(d, key)
	case "R":
		d.scanSessions()
	case "Home", "g":
		f.cursor = 0
	case "End", "G":
		f.move(len(f.rows))
	case "Up", "k":
		f.move(-1)
	case "Down", "j":
		f.move(1)
	case "PgUp":
		f.move(-f.height)
	case "PgDn":
		f.move(f.height)
	case "Enter":
		if f.cursor < len(f.rows) && f.rows[f.cursor].ref.Valid() {
			m.openLinked(d, f.rows[f.cursor].ref)
		} else {
			f.toggle(d)
		}
	case "L":
		m.linkFolderRow(ch)
	}
}

func (f *folderBrowser) add(text string, style tcell.Style) {
	f.rows = append(f.rows, folderRow{text: text, style: style})
}

func (f *folderBrowser) path(prefix, name string, width int, style tcell.Style) {
	for _, line := range wrapCenter(folderLabel(name), width-runewidth.StringWidth(prefix)) {
		f.add(prefix+line, style)
		prefix = strings.Repeat(" ", runewidth.StringWidth(prefix))
	}
}

func (f *folderBrowser) tree(v *checkoutView, dir string, depth int, accent tcell.Style) {
	page, ok := v.tree[dir]
	indent := strings.Repeat("  ", min(8, depth))
	normal := tcell.StyleDefault
	switch {
	case !ok:
		f.add(indent+"Reading…", normal.Dim(true))
		return
	case page.unavailable:
		f.add(indent+"Folder unavailable", normal)
		return
	case len(page.entries) == 0:
		f.add(indent+"No visible entries", normal.Dim(true))
	}
	for _, e := range page.entries {
		path := filepath.Join(dir, e.Name())
		name := folderLabel(e.Name())
		if e.IsDir() {
			mark := "▸ "
			if f.expanded[path] {
				mark = "▾ "
			}
			f.rows = append(f.rows, folderRow{text: indent + mark + name + "/" + v.labels[path], dir: path, style: accent})
			if f.expanded[path] {
				f.tree(v, path, depth+1, accent)
			}
		} else {
			if e.Type()&os.ModeSymlink != 0 {
				name += " @"
			}
			f.add(indent+"  "+name+v.labels[path], normal)
			f.rows[len(f.rows)-1].path = path
			f.showLinks(path, accent)
		}
	}
	if page.partial {
		f.add(indent+"First 256 entries only", normal.Dim(true))
	}
}

// Inspect only this terminal's process group. Never read a PTY buffer,
// command line, or another window. A foreground shell may still have
// background jobs, so don't call the tab idle.
func (p *paneShell) boardJob() string {
	if p.exited() {
		return "exited"
	}
	if p.remote != nil || p.master == nil || p.cmd == nil || p.cmd.Process == nil {
		return "open · job unknown"
	}
	if raw, err := p.master.SyscallConn(); err == nil {
		group := 0
		err = raw.Control(func(fd uintptr) { group, _ = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP) })
		if err == nil && group > 1 {
			if group == p.cmd.Process.Pid {
				return "shell in front"
			}
			return "foreground job"
		}
	}
	return "open · job unknown"
}

func (f *folderBrowser) activity(ch *centerChat, width int, accent tcell.Style) {
	d := ch.direct
	normal := tcell.StyleDefault
	if d.presenceFailed {
		f.add("Open chats unavailable", normal)
	}
	for i, g := range d.launchGroups() {
		prefix := "  "
		if i == 0 {
			prefix = "Here · "
		}
		// Keep the last component readable on a narrow panel.
		if g.dir != "" && runewidth.StringWidth(prefix+folderLabel(g.dir)) > width && !strings.HasSuffix(g.dir, "/") {
			f.path(prefix, filepath.Dir(g.dir), width, accent)
			f.path("  ", "/"+filepath.Base(g.dir), width, accent)
		} else {
			f.path(prefix, g.dir, width, accent)
		}
		for _, row := range g.chats {
			label, status := row.ID[:min(10, len(row.ID))], "turn unknown"
			switch {
			case row.ID == d.session.ID:
				label, status = "This chat", "no active turn"
				if ch.run != nil {
					status = "in turn"
				}
				if d.stopping {
					status = "stopping"
				} else if ch.pendingReview() != "" {
					status = "needs you"
				}
			case row.InTurn:
				status = "in turn"
			case row.TurnKnown:
				status = "no active turn"
			}
			f.add("  "+label+" · "+status, normal)
			if d.privateWork() {
				for _, ref := range d.taskTab.chatGoals(d, row.ID) {
					f.add("    ↳ "+d.taskTab.goalTitle(ref), accent)
					f.rows[len(f.rows)-1].ref = ref
				}
			}
		}
	}
	f.add("Jobs · this Manager", accent)
	if step := d.activity.active; ch.run != nil && step != nil {
		label := "Tool in progress"
		if step.name == "shell" {
			label = "Shell in progress"
		}
		f.add("  "+label, normal)
	} else if ch.run != nil {
		f.add("  Chat turn in progress", normal)
	} else {
		f.add("  No active chat turn", normal)
	}
	for i := len(d.activity.recent) - 1; i >= 0; i-- {
		if s := d.activity.recent[i]; s.name == "shell" {
			f.add("  Last shell · "+s.outcome, normal)
			break
		}
	}
	if d.board != nil && d.board.task != nil && d.board.task.prompt == "" {
		f.add("  Handoff · "+d.board.task.status, normal)
	}
	if d.dockView != nil {
		for i, tab := range d.dockView.tabs {
			f.add(fmt.Sprintf("  Terminal %d · %s", i+1, tab.boardJob()), normal)
		}
	}
	if !d.privateWork() || len(d.links.Entries) == 0 {
		f.add("Unlinked · no task inferred", normal.Dim(true))
	} else {
		f.add("Jobs alone do not link work", normal.Dim(true))
	}
	if d.privateWork() {
		f.add("This chat · recent turns", accent)
		for i := len(ch.turns); i > max(0, len(ch.turns)-24); i-- {
			if ch.turns[i-1].boardEvent {
				continue
			}
			text := fmt.Sprintf("  Turn %d", i)
			var linked []direct.WorkEntry
			for _, e := range d.links.Entries {
				if e.Session == d.session.ID && e.Turn == i && d.onBoard(e.Work) {
					linked = append(linked, e)
				}
			}
			if len(linked) == 0 {
				text += " · unassigned"
			}
			f.add(text, normal)
			f.rows[len(f.rows)-1].turn = i
			for _, e := range linked {
				f.linkRow(e, accent)
			}
		}
	}
}

func (c *center) drawFolders(put func(int, tcell.Style, string), accent tcell.Style, x, width, h int) {
	ch := c.chat
	d := ch.direct
	f := d.taskTab.browser
	w := d.workspace
	v := w.view
	f.byPath = map[string][]direct.WorkEntry{}
	for _, e := range d.links.Entries {
		if e.Path != "" && e.Directory == w.root.dir && d.onBoard(e.Work) {
			f.byPath[e.Path] = append(f.byPath[e.Path], e)
		}
	}
	selected := ""
	if f.cursor < len(f.rows) {
		selected = f.rows[f.cursor].dir
	}
	f.rows = nil
	normal := tcell.StyleDefault
	title := "Folders · private"
	switch f.page {
	case "A":
		title = "Activity · private"
		f.activity(ch, width-2, accent)
	case "C":
		title = "Changes · unlinked · private"
		if len(f.byPath) > 0 {
			title = "Changes · private links"
		}
		if v == nil || v.problem != "" {
			f.add(v.summary(width-2), accent)
		} else {
			f.path("", v.summary(0), width-2, accent)
			f.add("Index / worktree · ?? untracked", normal.Dim(true))
			for _, change := range v.changes {
				start := len(f.rows)
				f.path(change.code+"  ", change.path, width-2, normal)
				for j := start; j < len(f.rows); j++ {
					f.rows[j].path, f.rows[j].code = change.path, change.code
				}
				f.showLinks(change.path, accent)
			}
			if len(v.changes) < v.total {
				f.add("First 512 changes only", normal.Dim(true))
			}
			if v.total == 0 {
				f.add("No changes reported here", normal)
			}
		}
	default:
		f.path("", w.root.dir, width-2, accent)
		f.add(v.summary(width-2), normal.Dim(true))
		if v != nil && v.tree != nil {
			f.tree(v, ".", 0, accent)
		}
	}
	if f.target != nil {
		title = fmt.Sprintf("Link to #%s r%d", f.target.ref.Goal, f.target.goals[f.target.index].GoalRevision)
	}
	if d.taskTab.notice != "" {
		title = d.taskTab.notice
	}
	if f.message != "" {
		title = f.message
	}
	put(2, accent.Bold(true), title)
	if f.chooseFolder && v != nil && v.tree != nil {
		if _, ready := v.tree["."]; ready {
			f.chooseFolder = false
			if i := slices.IndexFunc(f.rows, func(r folderRow) bool { return r.dir != "" }); i >= 0 {
				f.cursor = i
			}
		}
	} else if selected != "" {
		if i := slices.IndexFunc(f.rows, func(r folderRow) bool { return r.dir == selected }); i >= 0 {
			f.cursor = i
		}
	}
	f.height = max(1, h-6)
	f.move(0)
	f.first = max(0, min(f.first, f.cursor, len(f.rows)-f.height), f.cursor-f.height+1)
	for i, row := range f.rows[f.first:min(len(f.rows), f.first+f.height)] {
		mark := "  "
		if i+f.first == f.cursor && ch.menu != nil {
			mark = "› "
			row.style = row.style.Reverse(true)
		}
		put(3+i, row.style, mark+row.text)
	}
	if ch.menu == nil {
		c.controlsRow(put, x, h-2, width, "Focus", "focusFolders", "Tasks", "focusBoard", "Hide", "hide")
		return
	}
	c.controlsRow(put, x, h-3, width, "F tree", "F", "C changes", "C", "A activity", "A")
	if f.cursor < len(f.rows) && d.privateWork() {
		row := f.rows[f.cursor]
		if row.path != "" || row.turn > 0 || row.ref.Valid() {
			action, key := "L link task", "L"
			if row.ref.Valid() {
				action, key = "Enter open", "Enter"
			}
			c.controlsRow(put, x, h-2, width, action, key, "Esc back", "Esc", "↑", "Up", "↓", "Down")
			return
		}
	}
	if f.page == "F" {
		action := "Enter expand"
		if f.cursor < len(f.rows) && f.expanded[f.rows[f.cursor].dir] {
			action = "Enter collapse"
		}
		c.controlsRow(put, x, h-2, width, "Esc tasks", "Esc", action, "Enter", "↑", "Up", "↓", "Down")
	} else {
		c.controlsRow(put, x, h-2, width, "Esc tasks", "Esc", "R refresh", "R", "↑", "Up", "↓", "Down")
	}
}

func (f *folderBrowser) linkRow(e direct.WorkEntry, accent tcell.Style) {
	f.rows = append(f.rows, folderRow{text: fmt.Sprintf("    ↳ #%s r%d", e.Work.Goal, e.Intent), ref: e.Work, style: accent})
}
func (f *folderBrowser) showLinks(path string, accent tcell.Style) {
	for _, e := range f.byPath[path] {
		f.linkRow(e, accent)
	}
}

func (m *taskMenu) linkFolderRow(ch *centerChat) {
	d, f := ch.direct, m.browser
	if !d.privateWork() || f.cursor >= len(f.rows) {
		return
	}
	row := f.rows[f.cursor]
	e := d.sourceEntry()
	switch {
	case row.path != "":
		e.Path, e.Code = row.path, row.code
		if v := d.workspace.view; v != nil && !v.observed.IsZero() {
			e.At = v.observed
		}
		if d.workspace.view == nil || !d.workspace.view.matches(e) {
			f.message = "File changed · refresh"
			return
		}
	case row.turn > 0:
		if ch.run != nil {
			f.message = "Wait for this turn to finish"
			return
		}
		h := d.session.History()
		if row.turn > len(h) || h[row.turn-1].BoardEvent {
			f.message = "Source unavailable"
			return
		}
		result := direct.PreviousResults(h[row.turn-1])
		e.Results, e.Omitted = result.Results, result.Omitted
		e.Turn = row.turn
		e.Branch = "" // older turns did not record the checkout
	default:
		f.message = "Select a file or a turn"
		return
	}
	if f.target != nil {
		if err := f.target.refresh(d, true); err != nil {
			f.message = err.Error()
			return
		}
		m.work = f.target
		m.work.attach = &e
		m.previewLink(d)
	} else {
		m.openWork(d, direct.WorkRef{}, 0)
		if m.work == nil {
			return
		}
		m.work.attach = &e
	}
	m.browser = nil
}
