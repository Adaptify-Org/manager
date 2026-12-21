package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"manager/internal/board"
	"manager/internal/direct"
	"manager/runtime"
)

// A draft is local to this terminal, work, audience and recipient. Never move
// text between chat, a note, a request or a different partner's composer.
type workDraft struct {
	ref      direct.WorkRef
	kind, to string
}

type workPane struct {
	details           *linkReview
	attach            *direct.WorkEntry
	attempt           *privateAttempt
	questions         []runtime.WorkQuestion
	question          int
	closing           bool
	team              *partnerTeam
	link, selection   *boardLink
	addr              runtime.InboxAddress
	reader            string
	goals             []board.Goal
	index, linkCard   int
	ref               direct.WorkRef
	mode, to, preview string
	post              *runtime.WorkReview
	pair              *runtime.PairReview
}

func workReference(link *boardLink, addr runtime.InboxAddress, reader, id string) direct.WorkRef {
	return direct.WorkRef{Team: link.team.ID, Registration: link.revision, Actor: reader, Project: addr.Project, Workspace: string(addr.WorkspaceID), Goal: id}
}

func (m *taskMenu) openWork(d *harnessView, ref direct.WorkRef, linkCard int) {
	b := d.selectedBoard()
	if b == nil || b.problem != "" {
		m.notice = "Open the workspace Board first"
		return
	}
	w := &workPane{ref: ref, link: b.client, selection: b.client, addr: b.address, reader: b.actor, linkCard: linkCard}
	var err error
	if w.link == nil {
		// A deliberate Enter can reopen an exact bookmark after restart. Never
		// replace an existing Board or cross a pinned Actor's workspace.
		if !ref.Valid() || d.actorLease != nil {
			m.notice = "Connect the workspace in Center first"
			return
		}
		w.team, err = selectPartnerTeam(ref.Team)
		if err == nil {
			w.addr, err = runtime.BoardAddress(ref.Project, ref.Workspace)
		}
		if err == nil {
			w.reader = ref.Actor
			w.link, err = openBoard(w.team.Project, w.reader)
		}
	} else {
		w.team, err = selectPartnerTeam(w.link.team.ID)
	}
	if err != nil || w.link == nil || w.team.Project.Dir != w.link.team.Dir {
		m.notice = "Board unavailable · check team and access"
		return
	}
	if err = w.refresh(d, false); err != nil {
		m.notice = err.Error()
		return
	}
	d.loadLinks()
	m.work = w
	m.scroll = 0
}

func (w *workPane) check(d *harnessView) error {
	b := d.selectedBoard()
	if b == nil || b.problem != "" || b.client != w.selection || w.selection != nil && (w.reader != b.actor || w.addr != b.address) || w.ref.Goal != "" && w.ref != workReference(w.link, w.addr, w.reader, w.ref.Goal) {
		return errors.New("Board changed · check team, reader and workspace")
	}
	if r, err := w.team.snapshot(); err != nil || r.Revision != w.link.revision {
		return errTeamUnavailable
	}
	return nil
}

// Explicit navigation and review use the same passive reader as the overview,
// never a cached view as authority, a title lookup, or a new watch.
func (w *workPane) refresh(d *harnessView, sameIntent bool) error {
	if err := w.check(d); err != nil {
		return err
	}
	view, questions, err := w.link.WorkSnapshot(w.addr)
	if err != nil {
		return err
	}
	if len(view.Goals) == 0 {
		return errors.New("No shared work here · s to share a card")
	}
	if id := w.ref.Goal; id != "" {
		pos := slices.IndexFunc(view.Goals, func(g board.Goal) bool { return g.GoalID == id })
		if pos < 0 {
			return errors.New("Work unavailable · no matching ID")
		}
		if sameIntent && (view.Goals[pos].Mark != w.goals[w.index].Mark || view.Goals[pos].State != w.goals[w.index].State) {
			return errors.New("Work changed · draft kept · Esc then R refresh")
		}
		w.index = pos
	}
	w.questions = slices.DeleteFunc(questions, func(q runtime.WorkQuestion) bool { return q.Request.GoalID != w.ref.Goal })
	w.goals = view.Goals
	return nil
}

func (w *workPane) key() workDraft {
	k := workDraft{w.ref, w.mode, w.to}
	if w.mode == "turn" {
		k.to = fmt.Sprint(w.goals[w.index].GoalRevision)
	}
	return k
}
func (d *harnessView) keepWork(k workDraft, text string) {
	if d.workDrafts == nil {
		d.workDrafts = map[workDraft]string{}
	}
	if text == "" {
		delete(d.workDrafts, k)
	} else {
		d.workDrafts[k] = text
	}
}
func (m *taskMenu) composeWork(d *harnessView, kind, to string) {
	w := m.work
	w.mode, w.to, w.preview = kind, to, ""
	m.newIdea = false
	w.post, w.pair = nil, nil
	text := d.workDrafts[w.key()]
	if text == "" && kind == "revise" {
		text = w.goals[w.index].Text
	}
	m.editor = tview.NewTextArea().SetMaxLength(512).SetTextStyle(tcell.StyleDefault).SetText(text, true)
	m.editor.SetBackgroundColor(tcell.ColorDefault)
	m.editor.Focus(nil)
	m.scroll = 0
}

func (m *taskMenu) previewWork(d *harnessView) {
	w := m.work
	text := m.editor.GetText()
	if strings.TrimSpace(text) == "" || len(text) > 512 || strings.ContainsAny(text, "\n\t\r") {
		m.notice = "Use one line up to 512 bytes"
		return
	}
	d.keepWork(w.key(), text)
	if err := w.refresh(d, true); err != nil {
		m.notice = err.Error()
		return
	}
	g := w.goals[w.index]
	if w.mode == "turn" {
		m.previewAttempt(d, text)
		return
	}
	if w.mode == "recipient" {
		m.composeWork(d, "ask", text)
		return
	}
	header := fmt.Sprintf("#%s r%d · %s via %s\n%s · %s\n%s\n\n", g.GoalID, g.GoalRevision, w.ref.Team, w.reader, w.addr.Project, w.addr.WorkspaceID, g.Text)
	if w.mode == "pair" {
		if d.actorLease == nil {
			m.notice = "Pair inside an Actor window"
			return
		}
		q, err := d.actorLease.ReviewWorkExchange(w.link.Inbox, w.addr, g.GoalID, g.GoalRevision, text)
		if err != nil {
			m.notice = err.Error()
			return
		}
		w.pair = q
		w.preview = header + fmt.Sprintf("Allow %s ↔ %s until %s?\nNext new Actor invitation on this revision only. One paid Board reply and one matching continuation in the original session. Multiple model calls possible. No shell or cold start. This is not a request from @user.", w.reader, text, q.Until().Local().Format(time.RFC3339))
	} else {
		q, err := w.link.ReviewWork(w.addr, g.GoalID, g.GoalRevision, w.mode, w.to, text)
		if err != nil {
			m.notice = err.Error()
			return
		}
		w.post = q
		title := map[string]string{"ask": "Ask " + w.to, "note": "Shared note", "revise": "Replace objective · prior intent and records retained"}[w.mode]
		w.preview = header + title + " as @user\nVisible to Board readers and watches\n" + q.Effect() + "\n\n" + text
		if w.mode == "ask" {
			w.preview += "\n\nShares this question and objective, not private chat. A matching grant may spend a Board-only turn; no shell, assignment or retry grant."
		}
	}
	m.editor = nil
	m.scroll = 0
}

func (m *taskMenu) confirmWork(d *harnessView) {
	w := m.work
	if err := w.check(d); err != nil {
		m.notice = err.Error()
		return
	}
	var err error
	switch {
	case w.mode == "bookmark":
		if err := w.refresh(d, true); err != nil {
			m.notice = err.Error()
			return
		}
		if !m.saveWorkChat(d) {
			return
		}
	case w.linkCard != 0:
		if err := w.refresh(d, true); err != nil {
			m.notice = err.Error()
			return
		}
		if !m.save(d, w.linkCard, func(b *direct.TaskBoard) { b.Card(w.linkCard).Work = w.ref }) {
			return
		}
		w.linkCard = 0
		m.notice = "Linked locally · no publication"
	case w.pair != nil:
		err = w.pair.Confirm()
		m.notice = "Pair active · x to pause"
	case w.post != nil:
		var mark board.Mark
		mark, err = w.post.Confirm()
		m.notice = "Shared · " + mark.Kind
		if mark.NeedID != "" {
			m.notice += " #" + mark.NeedID
		}
	default:
		return
	}
	if err != nil {
		m.notice = err.Error()
		return
	}
	d.keepWork(w.key(), "")
	w.mode, w.to, w.preview = "", "", ""
	w.pair, w.post = nil, nil
	m.scroll = 0
	if err := w.refresh(d, false); err != nil {
		m.work = nil
		m.notice += " · reopen to refresh"
	}
}

func (c *center) workKey(k *tcell.EventKey) {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	w := m.work
	if m.editor != nil {
		switch k.Key() {
		case tcell.KeyEscape:
			d.keepWork(w.key(), m.editor.GetText())
			m.editor = nil
			w.mode, w.to = "", ""
			m.notice = "Draft kept in this window"
		case tcell.KeyEnter:
			m.previewWork(d)
		default:
			m.editor.InputHandler()(k, nil)
		}
		return
	}
	key := k.Name()
	if k.Key() == tcell.KeyRune {
		key = string(k.Rune())
	}
	if w.details != nil {
		c.entryKey(key, k.Modifiers())
		return
	}
	if w.mode == "questions" {
		m.questionKey(d, key, k.Modifiers())
		return
	}
	if w.preview != "" {
		switch key {
		case "Esc":
			if w.mode == "link" {
				w.preview = ""
				w.mode = ""
				w.ref = direct.WorkRef{}
				m.scroll = 0
			} else if w.mode == "bookmark" {
				w.mode, w.preview = "", ""
				m.scroll = 0
			} else if w.linkCard != 0 {
				w.ref = direct.WorkRef{}
				w.preview = ""
			} else {
				w.attempt = nil
				m.composeWork(d, w.mode, w.to)
			}
		case "Up", "k":
			m.scroll = max(0, m.scroll-1)
		case "Down", "j":
			m.scroll++
		case "y":
			if k.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) == 0 {
				switch w.mode {
				case "link":
					m.confirmLink(d)
				case "turn":
					c.confirmAttempt()
				default:
					m.confirmWork(d)
				}
			}
		}
		return
	}
	if key == "Esc" || key == "q" {
		m.work = nil
		m.scroll = 0
		return
	}
	if w.ref.Goal == "" {
		switch key {
		case "Up", "k":
			w.index = max(0, w.index-1)
		case "Down", "j":
			w.index = min(len(w.goals)-1, w.index+1)
		case "Enter":
			g := w.goals[w.index]
			w.ref = workReference(w.link, w.addr, w.reader, g.GoalID)
			if err := w.refresh(d, true); err != nil {
				m.notice = err.Error()
				w.ref = direct.WorkRef{}
				return
			}
			if w.attach != nil {
				m.previewLink(d)
			} else if w.linkCard != 0 {
				w.preview = fmt.Sprintf("Link private card #%d to #%s r%d?\n%s\n%s via %s · %s\n%s\n\nPrivate bookmark only · no publication", w.linkCard, g.GoalID, g.GoalRevision, g.Text, w.ref.Team, w.reader, w.addr.Project, w.addr.WorkspaceID)
			}
		}
		return
	}
	switch key {
	case "E":
		m.inspectEntries(d)
	case "F", "C", "A":
		if d.privateWork() && d.onBoard(w.ref) {
			m.work = nil
			m.openFolders(d, key)
			m.browser.target = w
		}
	case "t":
		if !ch.canStartWork() {
			m.notice = "Finish pending work or save drafts first"
			return
		}
		if err := w.refresh(d, true); err != nil {
			m.notice = err.Error()
			return
		}
		m.composeWork(d, "turn", "")
	case "l":
		m.reviewWorkChat(d)
	case "r":
		if err := w.refresh(d, false); err != nil {
			m.notice = err.Error()
			return
		}
		if d.privateWork() && !d.loadLinks() {
			m.notice = "Private links unavailable"
			return
		}
		card, n := m.linkedChat(d)
		if card.Session == "" {
			m.notice = "No linked chat · l to link"
			return
		}
		if n > 1 && card.Session != d.session.ID {
			m.notice = "Choose source · E links or P notes"
			return
		}
		c.resumeCard(card)
	case "R":
		if err := w.refresh(d, false); err != nil {
			m.notice = err.Error()
			m.work = nil
		} else {
			m.scroll = 0
			d.loadLinks()
			m.notice = "Refreshed"
		}
	case "Up", "k":
		m.scroll = max(0, m.scroll-1)
	case "Down", "j":
		m.scroll++
	case "PgDn":
		m.scroll += 5
	case "PgUp":
		m.scroll = max(0, m.scroll-5)
	case "Q":
		if err := w.refresh(d, false); err != nil {
			m.notice = err.Error()
			m.work = nil
			return
		}
		if len(w.questions) == 0 {
			m.notice = "No open questions"
			return
		}
		w.mode, w.question, w.closing, m.scroll = "questions", 0, false, 0
	case "m", "Enter":
		c.discussWork()
	case "n":
		m.composeWork(d, "note", "")
	case "e":
		m.composeWork(d, "revise", "")
	case "a":
		m.composeWork(d, "recipient", "")
	case "p":
		if d.actorLease != nil {
			m.composeWork(d, "pair", "")
		} else {
			m.notice = "Open an Actor window to pair"
		}
	case "x":
		if d.actorLease != nil {
			if err := d.actorLease.PauseParticipation(); err != nil {
				m.notice = err.Error()
			} else {
				m.notice = "Automatic turns paused on this Actor"
			}
		}
	}
}

func workHistory(g board.Goal, goals []board.Goal) string {
	return workHistoryWithSummary(g, goals, "")
}

func workHistoryWithSummary(g board.Goal, goals []board.Goal, questions string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Now · r%d · %s · %s\n%s\n", g.GoalRevision, g.State, g.Scope, g.Text)
	b.WriteString(questions)
	if g.Holder != nil {
		fmt.Fprintf(&b, "Held by %s\n", g.Holder.Actor)
	}
	if g.Parent != "" {
		fmt.Fprintf(&b, "Parent #%s\n", g.Parent)
	}
	for _, other := range goals {
		if other.Parent == g.GoalID {
			fmt.Fprintf(&b, "Related #%s · %s\n", other.GoalID, other.Text)
		}
	}
	marks := slices.Clone(g.Journal)
	for _, e := range g.Evidence {
		if !slices.Contains(marks, e) {
			marks = append(marks, e)
		}
	}
	for rev := g.GoalRevision; rev > 0; rev-- {
		if rev != g.GoalRevision {
			fmt.Fprintf(&b, "\nEarlier · r%d · %s\n%s\n", rev, g.Prior[rev-1].Actor, g.Prior[rev-1].Text)
		}
		found := false
		for _, n := range marks {
			if n.GoalRevision != rev {
				continue
			}
			found = true
			fmt.Fprintf(&b, "%s · %s", n.Actor, n.Kind)
			if n.To != "" {
				fmt.Fprintf(&b, " → %s", n.To)
			}
			if n.NeedID != "" {
				fmt.Fprintf(&b, " #%s", n.NeedID)
			}
			if n.Text != "" {
				fmt.Fprintf(&b, ": %s", n.Text)
			}
			b.WriteByte('\n')
		}
		if !found {
			b.WriteString("No shared contributions on this revision.\n")
		}
	}
	if g.Unarchived > 0 {
		fmt.Fprintf(&b, "%d exit trails in rolling evidence only.\n", g.Unarchived)
	}
	return b.String()
}

func (c *center) drawWork(s tcell.Screen, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	m := c.chat.direct.taskTab
	w := m.work
	normal := tcell.StyleDefault
	g := w.goals[w.index]
	title := "Board / #" + g.GoalID
	text := w.preview
	if w.details != nil {
		title, text = c.entryView(put, x, width, h)
	} else if w.mode == "questions" {
		title = fmt.Sprintf("Question %d/%d", w.question+1, len(w.questions))
		text = w.questionText()
		if w.closing {
			title = "Review closure"
			c.controlsRow(put, x, h-2, width, "y close question", "y", "Esc back", "Esc")
		} else {
			c.controlsRow(put, x, h-2, width, "Enter review closure", "Enter", "Esc work", "Esc")
			c.controlsRow(put, x, h-3, width, "← previous", "Left", "→ next", "Right", "↑", "Up", "↓", "Down")
		}
	} else if text != "" {
		title = "Review · " + w.mode
		label := "y share"
		if w.mode == "turn" {
			title = "Review private turn"
			label = "y send turn"
		}
		if w.mode == "link" {
			title = "Review private link"
			label = "y link"
		}
		if w.pair != nil {
			label = "y allow"
		}
		if w.linkCard != 0 || w.mode == "bookmark" {
			title = "Review private bookmark"
			label = "y link"
		}
		c.controlsRow(put, x, h-2, width, label, "y", "Esc back", "Esc", "↑", "Up", "↓", "Down")
	} else if m.editor != nil {
		title = map[string]string{"turn": "One private turn · this chat", "recipient": "Ask · type an Actor name", "pair": "Pair · type a peer name", "note": "Shared note · no run", "ask": "Board request → " + w.to, "revise": "Revise shared objective"}[w.mode]
		put(1, accent, title)
		put(3, normal, fmt.Sprintf("#%s r%d · %s", g.GoalID, g.GoalRevision, g.Text))
		m.editor.SetRect(x, 5, width, max(1, h-9))
		m.editor.Draw(s)
		if w.mode == "turn" {
			put(h-3, warning, "Current account · tools unchanged")
		} else {
			put(h-3, warning, "Board readers · no private chat")
		}
		c.controlsRow(put, x, h-2, width, "Enter review", "Enter", "Esc keep", "Esc")
		return
	} else if w.ref.Goal == "" {
		title = "Open shared work"
		if w.attach != nil {
			title = "Link to which task?"
		}
		if w.linkCard != 0 {
			title = fmt.Sprintf("Link private #%d by ID", w.linkCard)
		}
		put(1, accent, title)
		first := max(0, w.index-max(1, h-6)+1)
		for i := first; i < min(len(w.goals), first+max(1, h-6)); i++ {
			g := w.goals[i]
			style := normal
			if i == w.index {
				style = accent.Reverse(true)
			}
			put(3+i-first, style, fmt.Sprintf("#%s r%d %s", g.GoalID, g.GoalRevision, g.Text))
		}
		c.controlsRow(put, x, h-2, width, "Enter select", "Enter", "Esc back", "Esc", "↑", "Up", "↓", "Down")
		return
	} else {
		text = workHistoryWithSummary(g, w.goals, w.openQuestions()+w.linkSummary(c.chat.direct))
		if g.Holder == nil && g.State == "open" {
			text += "No Actor has claimed this task.\n"
		}
		card, n := m.linkedChat(c.chat.direct)
		if card.Session != "" {
			if card.Session == c.chat.direct.session.ID {
				text += "Linked to this chat · private\n"
			} else {
				text += fmt.Sprintf("Private chat bookmarks: %d\n", n)
			}
		}
		if c.chat.direct.privateWork() && c.chat.direct.onBoard(w.ref) {
			c.controlsRow(put, x, h-4, width, "t turn", "t", "E links", "E", "C files", "C", "A turns", "A")
			c.controlsRow(put, x, h-3, width, "Esc back", "Esc", "m private", "m", "a ask", "a", "n note", "n", "↑", "Up", "↓", "Down")
		} else {
			c.controlsRow(put, x, h-4, width, "a ask", "a", "n note", "n", "m private", "m")
			c.controlsRow(put, x, h-3, width, "Esc back", "Esc", "Q questions", "Q", "e edit", "e", "R refresh", "R")
		}
		if c.chat.direct.actorLease != nil {
			c.controlsRow(put, x, h-2, width, "p pair", "p", "x pause turns", "x", "↑", "Up", "↓", "Down")
		} else {
			linkLabel, resumeLabel := "l Link this chat", ""
			if card.Session != "" {
				resumeLabel = "r Resume chat"
				if card.Session == c.chat.direct.session.ID {
					linkLabel, resumeLabel = "", "r Back to this chat"
				}
			}
			if c.chat.direct.session.ID == "ephemeral" {
				linkLabel = ""
			}
			c.controlsRow(put, x, h-2, width, linkLabel, "l", resumeLabel, "r", "Q questions", "Q", "e edit", "e", "R refresh", "R")
		}
	}
	put(1, accent, title)
	lines := wrapCenter(text, width)
	height := max(1, h-7)
	m.scroll = min(m.scroll, max(0, len(lines)-height))
	for i, line := range lines[m.scroll:min(len(lines), m.scroll+height)] {
		put(3+i, normal, line)
	}
}

func workExcerpt(g board.Goal) string {
	// Do not include linked children, a mixed private chat, or another goal.
	if len(g.Journal) > 8 {
		g.Journal = g.Journal[len(g.Journal)-8:]
	}
	return fmt.Sprintf("#%s · selected context; earlier records may be omitted\n%s", g.GoalID, workHistory(g, nil))
}
