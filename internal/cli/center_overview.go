package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/board"
	"manager/internal/direct"
	"manager/runtime"
)

type boardFeed struct {
	link    *boardLink
	addr    runtime.InboxAddress
	pending chan boardResult
	boardResult
}

// Shared rows are selected by workspace and stable goal ID, not by their
// current position. Never interpret a vanished goal as a private card.
type boardTarget struct {
	card int
	work direct.WorkRef
}

func (m *taskMenu) selectTarget(t boardTarget) {
	m.manual = false
	m.shared = t.work
	if t.work.Goal == "" {
		m.index = t.card
	}
}

func (m *taskMenu) moveTarget(key string) {
	// Private edits can arrive in the same frame as the next keystroke.
	if len(m.order) == 0 {
		for i := range m.rows {
			m.order = append(m.order, boardTarget{card: i})
		}
	}
	if len(m.order) == 0 {
		return
	}
	pos := slices.IndexFunc(m.order, func(t boardTarget) bool { return t.work == m.shared && (t.work.Goal != "" || t.card == m.index) })
	switch key {
	case "Down", "j":
		pos++
	case "Up", "k":
		pos--
	case "Home", "g":
		pos = 0
	case "End", "G":
		pos = len(m.order) - 1
	}
	m.selectTarget(m.order[max(0, min(pos, len(m.order)-1))])
}

type boardResult struct {
	view board.View
	err  error
}

// A replaced selection abandons the old buffered channel. Only the UI
// goroutine consumes results; rendering never waits behind the registry lock.
func (m *taskMenu) refreshWorkspace(d *harnessView) {
	b := d.selectedBoard()
	if b == nil || b.client == nil {
		m.live = boardFeed{}
		return
	}
	link, addr := b.client, b.address
	if link != m.live.link || addr != m.live.addr {
		m.live = boardFeed{link: link, addr: addr}
	}
	if m.live.pending != nil {
		return
	}
	out := make(chan boardResult, 1)
	m.live.pending = out
	go func() { v, err := link.BoardSnapshot(addr); out <- boardResult{v, err} }()
}

// A card can occupy several screen rows. Only rows of a private card have
// an index into the editor; shared contributions are never editable here.
type boardLine struct {
	text  string
	style tcell.Style
	card  int
	goal  string
}

type boardCanvas struct {
	width           int
	lines           []boardLine
	accent, warning tcell.Style
}

func (b *boardCanvas) add(text string, style tcell.Style) {
	b.lines = append(b.lines, boardLine{text: text, style: style, card: -1})
}

func (b *boardCanvas) heading(label string) {
	if len(b.lines) > 0 {
		b.add("", tcell.StyleDefault)
	}
	b.add("╭─ "+label, b.accent.Bold(true))
}

func (b *boardCanvas) item(prefix, text string, style tcell.Style, card int) {
	// Keep long drafts and running prompts from dominating the Board.
	preview := card >= 0 || prefix == "│ ● "
	if preview {
		for i := range text {
			if i > 12*b.width {
				text = text[:i] + "…"
				break
			}
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	rows := wrapCenter(text, b.width-5)
	if preview && len(rows) > 2 {
		rows = rows[:2]
		rows[1] += "…"
	}
	for i, line := range rows {
		if i > 0 {
			prefix = "│   "
		}
		b.lines = append(b.lines, boardLine{text: prefix + line, style: style, card: card})
	}
}

func (b *boardCanvas) workspace(v board.View) {
	normal := tcell.StyleDefault
	seen := make(map[board.Mark]bool)
	for _, g := range v.Goals {
		title := g.Text
		if g.State != "open" {
			title += " · " + g.State
		}
		start := len(b.lines)
		b.item("│ ◆ ", title, normal.Bold(true), -1)
		for i := start; i < len(b.lines); i++ {
			b.lines[i].goal = g.GoalID
		}
		if g.Holder != nil {
			b.item("│ ↳ ", g.Holder.Actor+" claimed this goal", b.accent, -1)
		}
		for _, e := range g.Evidence {
			b.item("│ ↳ ", fmt.Sprintf("r%d · %s · %s: %s", e.GoalRevision, e.Actor, e.Kind, e.Text), normal, -1)
			seen[e] = true
		}
	}
	for _, n := range v.Needs {
		if n.Kind != "need" {
			continue
		}
		heading := "Question · " + n.Actor
		if n.To != "" {
			heading += " → " + n.To
		}
		if n.GoalID != "" {
			heading += fmt.Sprintf(" · #%s r%d", n.GoalID, n.GoalRevision)
		}
		b.heading(heading)
		b.item("│ ◇ ", n.Text, b.warning, -1)
		for _, a := range v.Needs {
			if a.Kind == "answer" && a.NeedID == n.NeedID {
				b.item("│ ↳ ", a.Actor+": "+a.Text, normal, -1)
			}
		}
	}
	claims := false
	for _, claim := range v.Claims {
		if claim.GoalID != "" {
			continue
		}
		if !claims {
			b.heading("Workspace claims")
			claims = true
		}
		b.item("│ ● ", claim.Actor+" · "+claim.Scope, normal, -1)
	}
	notes := false
	for i := len(v.Notes) - 1; i >= 0; i-- {
		n := v.Notes[i]
		if seen[n] {
			continue
		}
		if !notes {
			b.heading("Recent notes")
			notes = true
		}
		b.item("│ · ", n.Actor+" · "+n.Kind+": "+n.Text, normal, -1)
	}
}

func (m *taskMenu) drawOverview(ch *centerChat, put func(int, tcell.Style, string), accent, warning tcell.Style, width, height int) {
	d := ch.direct
	normal := tcell.StyleDefault
	muted := normal.Dim(true)
	b := boardCanvas{width: width, accent: accent, warning: warning}
	selected := -1
	cards := func(title string, states ...string) {
		shown := false
		for i, c := range m.rows {
			for _, state := range states {
				if state != c.State {
					continue
				}
				if !shown {
					b.heading(title + " · private")
					shown = true
				}
				prefix := "│ ○ "
				switch state {
				case direct.Focus:
					prefix = "│ ◆ "
				case direct.Parked:
					prefix = "│ ◌ "
				case direct.Sent:
					prefix = "│ ↗ "
				case direct.Done:
					prefix = "│ ✓ "
				}
				style := normal
				text := c.Text
				if c.Work.Valid() {
					text = "↗ " + text
				}
				b.item(prefix, text, style, i)
			}
		}
	}
	if d.question != nil || d.signIn != nil || d.clarify != nil {
		b.heading("Needs attention")
		if d.clarify != nil {
			b.item("│ ◇ ", "Assistant question · /answer", warning, -1)
		}
		if d.question != nil {
			b.item("│ ◇ ", d.question.from+" · /reply", warning, -1)
		}
		if d.signIn != nil {
			b.item("│ ◇ ", "Sign-in paused · /login", warning, -1)
		}
	}
	if ch.run != nil {
		b.heading(fmt.Sprintf("This chat · %s · %s", ch.key.actor, time.Since(ch.started).Truncate(time.Second)))
		b.item("│ ● ", ch.run.prompt, normal, -1)
	} else if len(ch.turns) > 0 && !ch.turns[len(ch.turns)-1].boardEvent {
		// A preview of this chat only, not a goal, work claim or message.
		last := ch.turns[len(ch.turns)-1].Prompt
		if last != "" && !slices.ContainsFunc(m.rows, func(c direct.TaskCard) bool { return c.Text == last }) {
			b.heading("Last request · private")
			b.item("│ ● ", last, normal, -1)
		}
	}
	if d.board != nil && d.board.result() != nil {
		b.heading("Running handoff")
		b.item("│ ● ", strings.Split(d.board.task.destination, "\n")[0], normal, -1)
	}
	cards("On my mind", direct.Focus, direct.Idea)
	link := d.selectedBoard()
	if link != nil && link.client != nil {
		if m.live.link != link.client || m.live.addr != link.address {
			m.refreshWorkspace(d)
		}
		select {
		case r := <-m.live.pending:
			m.live.boardResult = r
			m.live.pending = nil
		default:
		}
		title := "Shared · " + link.client.team.Display() + " / " + link.address.Project
		if n := len(m.live.view.Goals); n > 0 {
			title += fmt.Sprintf(" · %d", n)
		}
		b.heading(title)
		if m.live.err != nil {
			b.add("│ Board unavailable · check Center", warning)
		} else {
			count := len(b.lines)
			b.workspace(m.live.view)
			if len(b.lines) == count {
				if m.live.pending != nil {
					b.add("│ Loading shared work…", muted)
				} else {
					b.add("│ No shared work yet", muted)
				}
			}
		}
	}
	if d.team != nil {
		b.heading("Team · " + d.team.Display())
		for _, text := range strings.Split(d.teamView.text, "\n") {
			if text != "" {
				b.item("│   ", text, normal, -1)
			}
		}
	}
	cards("Parked", direct.Parked)
	cards("Handoffs", direct.Sent)
	cards("Marked done", direct.Done)
	if len(m.rows) == 0 && (link == nil || link.client == nil || len(m.live.view.Goals) == 0) {
		b.heading("Capture a private idea")
		if ch.menu == nil {
			b.add("│ Choose New idea to write a note", normal)
			b.add("│ /save   Keep the last reply", normal)
		} else {
			b.add("│ n  Write a note", normal)
			b.add("│ c  Save your draft", normal)
		}
	}
	if link == nil || link.client == nil {
		b.add("", normal)
		if link != nil && link.problem != "" {
			b.item("│   ", link.problem, warning, -1)
		} else {
			b.add("Tab Center · b open shared Board", muted)
		}
	}
	m.order = m.order[:0]
	for i, line := range b.lines {
		if line.goal == "" && line.card < 0 {
			continue
		}
		t := boardTarget{card: line.card}
		if line.goal != "" {
			t.work = workReference(link.client, link.address, link.actor, line.goal)
			if len(m.rows) == 0 && m.shared.Goal == "" {
				m.shared = t.work
			}
		}
		if len(m.order) > 0 && m.order[len(m.order)-1] == t {
			continue
		}
		m.order = append(m.order, t)
		if t.work == m.shared && (line.goal != "" || line.card == m.index) {
			selected = i
			if ch.menu != nil && !m.manual {
				b.lines[i].text = "›" + strings.TrimPrefix(line.text, "│")
				b.lines[i].style = accent.Bold(true)
			}
		}
	}
	height = max(1, height)
	if !m.manual && selected >= 0 && ch.menu != nil {
		m.first = max(0, min(m.first, selected), selected-height+1)
	}
	m.first = min(m.first, max(0, len(b.lines)-height))
	m.hits = map[int]boardTarget{}
	for i, l := range b.lines[m.first:min(len(b.lines), m.first+height)] {
		put(3+i, l.style, l.text)
		if l.card >= 0 {
			m.hits[3+i] = boardTarget{card: l.card}
		} else if l.goal != "" {
			m.hits[3+i] = boardTarget{card: -1, work: workReference(link.client, link.address, link.actor, l.goal)}
		}
	}
}
