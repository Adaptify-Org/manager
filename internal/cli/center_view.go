package cli

import (
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

// Paint plain graphemes, never terminal sequences or markup from a board.
func line(s tcell.Screen, x, y, width int, style tcell.Style, text string) {
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, text)
	g := uniseg.NewGraphemes(runewidth.Truncate(text, width, "…"))
	for g.Next() {
		r := g.Runes()
		if g.Width() == 0 {
			continue
		}
		s.SetContent(x, y, r[0], r[1:], style)
		x += g.Width()
	}
}

func (c *center) draw(s tcell.Screen) {
	c.controls = c.controls[:0]
	s.Clear()
	s.HideCursor()
	defer s.Show()
	w, h := s.Size()
	if w < 38 || h < 11 {
		line(s, 0, 0, w, tcell.StyleDefault, "Resize to 38 × 11 or larger")
		return
	}
	x, width := c.contentBounds(w)
	normal := tcell.StyleDefault
	bold := normal.Bold(true)
	accent := bold
	warning := bold
	if os.Getenv("NO_COLOR") == "" && s.Colors() > 0 {
		accent = bold.Foreground(tcell.ColorTeal)
		warning = bold.Foreground(tcell.ColorOlive)
	}
	put := func(y int, style tcell.Style, text string) { line(s, x, y, width, style, text) }
	if c.chat != nil {
		if box := c.chat.dialog(); box.title != "" {
			// Keep the existing dock behind the question, not another inspection pane.
			v := c.chat.inspect
			c.chat.inspect = nil
			c.drawChat(s, put, accent, warning, x, width, h)
			c.chat.inspect = v
			c.controls = nil
			c.drawDialog(s, box)
			return
		}
		c.drawChat(s, put, accent, warning, x, width, h)
		if c.chat.previewQuestion() {
			c.drawQuestionPreview(s)
		}
		return
	}
	if c.task != nil {
		c.drawTask(put, accent, width, h)
		if c.task.done != nil {
			c.control(x, h-2, "x cancel", "x")
		} else if c.task.prompt != "" {
			c.control(x, h-2, "y send", "y")
			c.control(x+9, h-2, "Esc edit", "Esc")
			c.control(x+20, h-2, "q discard", "q")
		} else {
			c.control(x, h-2, "h back", "h")
			c.control(x+9, h-2, "q close", "q")
		}
		return
	}
	if c.help {
		put(1, accent, "◆  MANAGER   /   Shortcuts")
		c.pageSize = h - 6
		c.helpScroll = min(c.helpScroll, max(0, len(centerHelp)-c.pageSize))
		for i, entry := range centerHelp[c.helpScroll:min(c.helpScroll+c.pageSize, len(centerHelp))] {
			put(3+i, accent, entry[0])
			line(s, x+12, 3+i, width-12, normal, entry[1])
		}
		footer := "? close   h back"
		if c.pageSize < len(centerHelp) {
			footer = fmt.Sprintf("j/k scroll   %d/%d   ? close", c.helpScroll+1, len(centerHelp)-c.pageSize+1)
		}
		put(h-2, accent.Underline(true), footer)
		c.control(x, h-2, "? close", "Esc")
		c.control(x+9, h-2, "h back", "Esc")
		return
	}
	title := "Actors"
	if c.issues {
		title = "Unavailable projects"
	}
	row := c.selected()
	if c.client != nil {
		title = c.address.Project + "  /  " + c.actor + "  ·  " + string(c.address.WorkspaceID)[:4] + "…" + string(c.address.WorkspaceID)[60:]
	}
	put(1, accent, "◆  MANAGER")
	line(s, x+13, 1, width-13, bold, title)
	switch {
	case c.detail:
		put(3, accent, row.tag+"   "+row.meta)
	case c.issues:
		put(3, normal, "Read only · no automatic migration")
	case c.client != nil:
		offset := 0
		for i, name := range c.boardTabs() {
			style := normal
			if i == c.tab {
				style = accent.Underline(true)
			}
			line(s, x+offset, 3, width-offset, style, name)
			offset += len(name) + 3
		}
	default:
		busy, waiting := 0, 0
		for _, r := range c.rows {
			if r.tag == "working" {
				busy++
			}
			if r.tag == "permission" {
				waiting++
			}
		}
		put(3, normal, fmt.Sprintf("%d actors   %d working   %d waiting", len(c.rows), busy, waiting))
	}
	if c.client == nil && !c.issues && !c.detail && c.filter == "" && len(c.unavailable) > 0 {
		prefix := fmt.Sprintf("%d actors   ", len(c.rows))
		label := fmt.Sprintf("I  %d unavailable projects", len(c.unavailable))
		put(3, normal, prefix+label)
		if c.editor == nil && !c.confirm {
			c.control(x+len(prefix), 3, label, "I")
		}
	}
	if !c.detail && c.editor == nil && c.filter == "" && !c.confirm && c.problem == "" {
		line(s, x+width-6, 4, 6, normal.Underline(true), "i Find")
		c.control(x+width-6, 4, "i Find", "i")
	}
	top, bottom := 5, h-3
	if c.filter != "" && !c.detail {
		put(4, accent, "/ "+c.filter+"   ·   Esc clear")
	}
	if c.problem != "" {
		put(top, warning, c.problem)
		c.controlsRow(put, x, h-2, width, "Esc back", "Esc", "q quit", "q")
		return
	}
	if c.notice != "" {
		bottom--
		put(bottom, warning, c.notice)
	}
	if c.editor != nil {
		bottom--
		label := c.action + "  › "
		if c.scope != "" && width >= 54 {
			label = runewidth.Truncate(c.scope, 16, "…") + " · " + label
		}
		put(bottom, accent, label)
		pad := runewidth.StringWidth(label)
		c.editor.SetRect(x+pad, bottom, width-pad, 1)
		c.editor.Draw(s)
	}
	height := bottom - top
	if c.detail {
		body := row.body
		if c.client == nil {
			body = row.title + "\n\n" + body
		}
		c.pageSize = height
		lines := wrapCenter(body, width)
		c.scroll = min(c.scroll, max(0, len(lines)-height))
		for i, text := range lines[c.scroll:min(c.scroll+height, len(lines))] {
			put(top+i, normal, text)
		}
		if len(lines) > height {
			put(4, normal, fmt.Sprintf("%d–%d of %d  ·  j/k scroll", c.scroll+1, c.scroll+height, len(lines)))
		}
	} else if len(c.rows) == 0 {
		empty := "No actors. Register a team with manager up."
		if c.client != nil {
			empty = []string{"No open needs. Press n to ask.", "No work yet. Press o to add a goal.", "No recent notes."}[c.tab]
		}
		if c.issues {
			empty = "No unavailable projects."
		}
		if c.filter != "" {
			empty = "No matches. Esc clears the filter."
		}
		put(top, normal, empty)
	} else {
		step := 1
		if width < 68 && height >= 4 {
			step = 2
		}
		visible := max(1, height/step)
		c.pageSize = visible
		first := max(0, min(c.firstRow, c.cursor, len(c.rows)-visible))
		first = max(first, c.cursor-visible+1)
		c.firstRow, c.rowStep = first, step
		tagWidth, meta := 0, 0
		for _, r := range c.rows {
			tagWidth = max(tagWidth, runewidth.StringWidth(r.tag))
			meta = max(meta, runewidth.StringWidth(r.meta))
		}
		meta = min(meta, width/3)
		for i, r := range c.rows[first:min(first+visible, len(c.rows))] {
			y := top + i*step
			style, marker := normal, "  "
			if first+i == c.cursor {
				style, marker = accent, "› "
			}
			tag := runewidth.StringWidth(r.tag)
			available := width - tagWidth - 2
			if step == 1 && width >= 68 {
				available -= meta + 2
				line(s, x+available+2, y, meta, normal, r.meta)
			}
			line(s, x, y, available, style, marker+r.title)
			tone := normal
			if r.tag == "unanswered" || r.tag == "permission" || r.tag == "blocked" {
				tone = warning
			}
			line(s, x+width-tag, y, tag, tone, r.tag)
			if step == 2 {
				put(y+1, normal, "  "+r.meta)
			}
		}
		if len(c.rows) > visible && c.filter == "" {
			put(4, normal, fmt.Sprintf("%d / %d", c.cursor+1, len(c.rows)))
		}
	}
	// Keep the shortcuts legible without making the whole footer compete with the selection.
	offset := 0
	for _, hint := range strings.Split(c.hints(width), "  ") {
		hint = strings.TrimSpace(hint)
		key, rest, _ := strings.Cut(hint, " ")
		if offset >= width {
			break
		}
		if (len(key) == 1 || key == "Enter" || key == "Tab" || key == "Esc" || key == "gt") && offset+runewidth.StringWidth(hint) <= width {
			action := key
			if action == "gt" {
				action = "Tab"
			}
			c.control(x+offset, h-2, hint, action)
			line(s, x+offset, h-2, width-offset, accent.Underline(true), key)
		} else {
			line(s, x+offset, h-2, width-offset, accent, key)
		}
		offset += runewidth.StringWidth(key) + 1
		if offset < width {
			line(s, x+offset, h-2, width-offset, normal, rest)
		}
		offset += runewidth.StringWidth(rest) + 2
	}
}

func (c *center) hints(width int) string {
	if c.editor != nil {
		switch c.action {
		case "Answer", "Question", "Goal":
			return "Enter post as @user   Esc cancel"
		case "Task":
			return "Enter review   Esc cancel"
		case "Workspace ID":
			return "Enter continue   Esc cancel"
		case "Find":
			return "Enter filter   Esc cancel"
		}
		return "Enter continue   Esc cancel"
	}
	if c.confirm {
		if c.selected().goal {
			return c.action + " goal?   y yes   Esc no"
		}
		return "Resolve?   y yes   Esc no"
	}
	if c.pendingG {
		return "g…   g top   t next   T previous"
	}
	if c.count > 0 {
		return fmt.Sprintf("%d…   j down   k up   G jump", c.count)
	}
	if c.issues && !c.detail {
		return "l view   h back   / find   ? help"
	}
	if len(c.selected().workProjects) > 0 {
		if c.detail {
			return "h back  w work chat  b board  ?"
		}
		return "w work chat  b board  l view  ?"
	}
	if c.detail {
		if c.selected().goal {
			return "h back  P park  D done  O reopen  X forget"
		}
		if c.selected().canRun {
			if c.selected().canOpen {
				return "c chat  t task  b board  h back  ?"
			}
			return "c chat   t task   h back   ?"
		}
		if c.client != nil && c.tab == needsTab {
			return "a answer   r resolve   h back   ?"
		}
		if c.selected().canOpen {
			return "b board   h back   ? help"
		}
		return "h back   ? help   q quit"
	}
	if len(c.rows) == 0 {
		if c.client != nil {
			return "Tab  o goal  n ask  c chat  ?"
		}
		if c.filter != "" {
			return "h clear   ? help   q quit"
		}
		return "? help   q quit"
	}
	keys := "j/k move   l view   / find   ? help   q quit"
	if c.client != nil {
		keys = "gt tabs   o goal   c chat   t task   n ask   / find   h back   ? help   q quit"
	} else if c.selected().canRun {
		keys = "j/k move   l view   c chat   t task   / find   ? help   q quit"
		if c.selected().canOpen {
			keys = "j/k move   l view   c chat   t task   b board   / find   ? help   q quit"
		}
	} else if c.selected().canOpen {
		keys = "j/k move   l view   b board   / find   ? help   q quit"
	}
	if runewidth.StringWidth(keys) <= width {
		return keys
	}
	if c.client != nil {
		return "gt tabs  o goal  c chat  n ask  ?"
	}
	if c.selected().canRun {
		if c.selected().canOpen {
			return "c chat   t task   b board   ? help"
		}
		return "c chat   t task   / find   ? help"
	}
	if c.selected().canOpen {
		return "j/k   l view   b board   ? help"
	}
	return "j/k   l view   / find   ? help"
}

func wrapCenter(text string, width int) []string {
	var lines []string
	for _, p := range strings.Split(text, "\n") {
		// Scan one screen line at a time instead of measuring the full
		// remaining paragraph for every break in a long model response.
		for len(p) > 0 {
			g := uniseg.NewGraphemes(p)
			used, cut, space := 0, len(p), 0
			for g.Next() {
				start, _ := g.Positions()
				if used+g.Width() > width && start > 0 {
					cut = start
					break
				}
				if g.Str() == " " {
					space = start
				}
				used += g.Width()
			}
			if cut == len(p) {
				break
			}
			if space > 0 {
				cut = space
			}
			lines = append(lines, p[:cut])
			p = strings.TrimLeft(p[cut:], " ")
		}
		lines = append(lines, p)
	}
	return lines
}

var centerHelp = [][2]string{
	{"j k   ↓ ↑", "Move or scroll"},
	{"Mouse", "Wheel scroll · drag to copy"},
	{"p", "Resume saved Actor chat"},
	{"h l", "Back / open"},
	{"gg G", "First / last"},
	{"5j  3G", "Down 5 / go to 3"},
	{"Ctrl-d/u", "Half page down / up"},
	{"i /", "Filter current list"},
	{"b", "Open actor board"},
	{"I", "Unavailable projects"},
	{"c", "Chat / resume"},
	{"w", "Private work chat"},
	{"t", "Draft task · y to send"},
	{"x", "Cancel running task"},
	{"gt gT", "Next / previous tab"},
	{"n", "Ask on board"},
	{"o", "Share a goal on Work"},
	{"a r", "Answer / resolve need"},
	{"Enter Esc", "Open / back"},
	{"? q", "Help / quit"},
}

func (c *center) boardTabs() []string {
	n := 0
	for _, m := range c.view.Needs {
		if m.Kind == "need" {
			n++
		}
	}
	return []string{fmt.Sprintf("Needs %d", n), fmt.Sprintf("Work %d", len(c.view.Claims)+len(c.view.Goals)), fmt.Sprintf("Recent %d", len(c.view.Notes))}
}
