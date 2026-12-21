package cli

import (
	"fmt"
	"slices"
	"strings"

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
	if len(m.order) == 0 && m.notes {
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
	text   string
	style  tcell.Style
	card   int
	goal   string
	folder string
}

type boardCanvas struct {
	width           int
	lines           []boardLine
	accent, warning tcell.Style
	here            map[string]bool
	local           map[string]string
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
	// Keep long private notes and claims from dominating the Board.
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
		if b.here[g.GoalID] {
			title += " · This chat"
		}
		if g.State != "" && g.State != "open" {
			title += " · " + g.State
		}
		start := len(b.lines)
		b.item("│ ◆ ", title, normal.Bold(true), -1)
		if local := b.local[g.GoalID]; local != "" {
			b.item("│ ↳ ", local, b.accent, -1)
		}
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
	m.folderSummary(ch, &b)
	cards := func(title string, states ...string) {
		if !m.notes {
			return
		}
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
				text := c.Text
				if c.Work.Valid() {
					text = "↗ " + text
				}
				b.item(prefix, text, normal, i)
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
	if d.board != nil && d.board.result() != nil {
		b.heading("Running handoff")
		b.item("│ ● ", strings.Split(d.board.task.destination, "\n")[0], normal, -1)
	}
	cards("Notes", direct.Focus, direct.Idea)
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
		b.heading("Tasks · " + link.client.team.Display() + " / " + link.address.Project)
		if m.live.err != nil {
			b.add("│ Board unavailable · check Center", warning)
		} else {
			if goals := m.live.view.Goals; len(goals) > 0 {
				open, held := 0, 0
				for _, g := range goals {
					if g.State == "open" {
						open++
					}
					if g.Holder != nil {
						held++
					}
				}
				b.add(fmt.Sprintf("│ %d open · %d claimed", open, held), muted)
			}
			count := len(b.lines)
			b.here = make(map[string]bool)
			for _, card := range m.rows {
				if card.Session != "" && card.Session == d.session.ID && card.Work.Valid() && card.Work == workReference(link.client, link.address, link.actor, card.Work.Goal) {
					b.here[card.Work.Goal] = true
				}
			}
			for _, e := range d.links.Entries {
				if e.Session == d.session.ID && e.Path == "" && d.onBoard(e.Work) {
					b.here[e.Work.Goal] = true
				}
			}
			b.local = m.localSummaries(d)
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
	if m.notes && len(m.rows) == 0 {
		b.heading("Notes · private")
		b.add("│ n write a note", muted)
	}
	if link == nil || link.client == nil {
		b.add("", normal)
		if link != nil && link.problem != "" {
			b.item("│   ", link.problem, warning, -1)
		} else {
			b.add("No shared Board selected", muted)
			b.add("Tab Center · b select a Board", muted)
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
			if (!m.notes || len(m.rows) == 0) && m.shared.Goal == "" {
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
	m.folderHits = map[int]string{}
	for i, l := range b.lines[m.first:min(len(b.lines), m.first+height)] {
		put(3+i, l.style, l.text)
		if l.folder != "" {
			m.folderHits[3+i] = l.folder
		} else if l.card >= 0 {
			m.hits[3+i] = boardTarget{card: l.card}
		} else if l.goal != "" {
			m.hits[3+i] = boardTarget{card: -1, work: workReference(link.client, link.address, link.actor, l.goal)}
		}
	}
}

// Keep local attribution outside board.View (also used for posts, watches
// and excerpts). Only this revision contributes to the compact summary.
func (m *taskMenu) localSummaries(d *harnessView) map[string]string {
	if !d.privateWork() {
		return nil
	}
	type summary struct {
		chats map[string]bool
		files int
		last  string
	}
	byID := map[string]*summary{}
	intent := map[string]int{}
	for _, g := range m.live.view.Goals {
		intent[g.GoalID] = g.GoalRevision
	}
	for _, e := range d.links.Entries {
		id := e.Work.Goal
		if intent[id] != e.Intent || !d.onBoard(e.Work) {
			continue
		}
		a := byID[id]
		if a == nil {
			a = &summary{chats: map[string]bool{}}
			byID[id] = a
		}
		if e.Path != "" {
			a.files++
			continue
		}
		a.chats[e.Session] = true
		if n := len(e.Results); n > 0 {
			a.last = shortResult(e.Results[n-1])
		}
		switch e.Attempt {
		case "started":
			a.last = d.attemptState(e)
		case "interrupted", "failed":
			a.last = e.Attempt
		}
	}
	labels := map[string]string{}
	for id, a := range byID {
		var parts []string
		add := func(n int, name string) {
			if n > 0 {
				if n > 1 {
					name += "s"
				}
				parts = append(parts, fmt.Sprintf("%d %s", n, name))
			}
		}
		add(len(a.chats), "chat")
		add(a.files, "file")
		if a.last != "" {
			parts = append(parts, a.last)
		}
		labels[id] = "Private · " + strings.Join(parts, " · ")
	}
	return labels
}
