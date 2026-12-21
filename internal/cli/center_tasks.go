// A personal board is a local modal, not a worker queue. The partner may
// stream, finish, or restore a failed prompt while a card is being edited.
package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"manager/internal/board"
	"manager/internal/direct"
	"manager/runtime"
)

const (
	taskScope   = "Scope · Enter to review"
	taskPublish = "Share goal?"
	taskDelete  = "Delete card?"
	taskDetails = "Card details"
	taskHelp    = "Task keys"
)

type shareGoal struct {
	link         *boardLink
	address      runtime.InboxAddress
	actor, scope string
}

type taskMenu struct {
	browser              *folderBrowser
	nav                  *chatNavigator
	chatHits             map[int]string
	folderHits           map[int]string
	work                 *workPane
	sourceTurn           int
	sourceSession        string
	live                 boardFeed
	hits                 map[int]boardTarget
	order                []boardTarget
	shared               direct.WorkRef
	manual, notes        bool
	share                *shareGoal
	board                direct.TaskBoard
	rows                 []direct.TaskCard
	index, first, scroll int
	editor               *tview.TextArea
	editingID            int
	newIdea              bool
	review               string
	picker               *center
	notice               string
}

func (d *harnessView) loadTasks() (*taskMenu, error) {
	if d.tasks == nil {
		d.tasks = &direct.TaskStore{}
	}
	b, err := d.tasks.Load()
	if err != nil {
		return nil, err
	}
	selected := 0
	if m := d.taskTab; m != nil && m.notes && len(m.rows) > 0 {
		selected = m.rows[m.index].ID
	}
	m := &taskMenu{}
	m.show(b, selected)
	return m, nil
}

func (c *center) openTasks() {
	ch, d := c.chat, c.chat.direct
	d.loadDirectoryBoard()
	m, err := d.loadTasks()
	if err != nil {
		c.notice = err.Error()
		return
	}
	editing := ch.editing
	if ch.inspect != nil {
		editing = editing || ch.inspect.wasEditing
		ch.inspect = nil
	}
	d.lab.visible = false
	d.usage.visible = false
	d.teamView.visible = false
	d.taskTab = m
	d.scanSessions()
	d.refreshTeam()
	m.refreshWorkspace(d)
	ch.menu = &chatMenu{wasEditing: editing, tasks: m}
	ch.editing = false
	c.pendingG, c.count = false, 0
}

func (m *taskMenu) show(board direct.TaskBoard, selectID int) {
	m.manual = false
	m.order, m.hits, m.shared = nil, nil, direct.WorkRef{}
	m.board = board
	m.rows = nil
	m.index, m.first, m.scroll = 0, 0, 0
	for _, state := range []string{direct.Focus, direct.Idea, direct.Parked, direct.Sent, direct.Done} {
		for i := len(board.Cards) - 1; i >= 0; i-- {
			card := board.Cards[i]
			if card.State != state {
				continue
			}
			if card.ID == selectID {
				m.index = len(m.rows)
			}
			m.rows = append(m.rows, card)
		}
	}
}

func (m *taskMenu) save(d *harnessView, id int, edit func(*direct.TaskBoard)) bool {
	b, err := d.tasks.Update(m.board.Revision, func(b *direct.TaskBoard) error { edit(b); return nil })
	if err != nil {
		m.notice = err.Error()
		return false
	}
	m.show(b, id)
	return true
}

func (m *taskMenu) add(d *harnessView, text, session string) bool {
	saved := m.save(d, m.board.NextID+1, func(b *direct.TaskBoard) {
		b.NextID++
		b.Cards = append(b.Cards, direct.TaskCard{ID: b.NextID, Text: text, State: direct.Idea, Session: session, Turn: m.sourceTurn})
	})
	if saved {
		m.notes = true
	}
	return saved
}

func (m *taskMenu) edit(id int, text string) {
	m.sourceTurn, m.sourceSession = 0, ""
	m.editingID = id
	m.newIdea = false
	m.editor = tview.NewTextArea().SetMaxLength(direct.TaskLimit).SetTextStyle(tcell.StyleDefault).SetText(text, true)
	m.editor.SetBackgroundColor(tcell.ColorDefault)
	m.editor.Focus(nil)
}

func (ch *centerChat) writeIdea() {
	m := ch.menu.tasks
	m.edit(0, "")
	m.newIdea = true
	if ch.pausedIdea != nil {
		m.editor = ch.pausedIdea
		ch.pausedIdea = nil
	}
	m.notice = ""
}

func (ch *centerChat) closeTasks() {
	ch.editing = ch.menu.wasEditing
	ch.menu = nil
}

func (c *center) taskMenuKey(k *tcell.EventKey) {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	m.notice = ""
	if m.nav != nil {
		c.chatsKey(k)
		return
	}
	if m.work != nil {
		c.workKey(k)
		return
	}
	if m.editor != nil {
		switch k.Key() {
		case tcell.KeyEscape:
			if m.newIdea && m.editor.GetTextLength() > 0 {
				ch.pausedIdea = m.editor
				m.notice = "Draft kept · i resume"
			}
			m.sourceTurn, m.sourceSession = 0, ""
			m.editor = nil
		case tcell.KeyEnter:
			text := m.editor.GetText()
			if strings.TrimSpace(text) == "" {
				m.notice = "Enter task text or Esc to cancel"
				return
			}
			if m.editingID == 0 {
				if m.add(d, text, m.sourceSession) {
					m.sourceTurn, m.sourceSession = 0, ""
					m.editor = nil
				}
			} else if m.save(d, m.editingID, func(b *direct.TaskBoard) { b.Card(m.editingID).Text = text }) {
				m.editor = nil
			}
		case tcell.KeyCtrlJ:
			m.editor.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), nil)
		default:
			m.editor.InputHandler()(k, nil)
		}
		return
	}
	key := k.Name()
	if k.Key() == tcell.KeyRune {
		key = string(k.Rune())
	}
	if m.browser != nil {
		m.folderKey(ch, key)
		return
	}
	if ch.panelTabsAvailable() {
		switch key {
		case "i":
			ch.enterPaneInput()
			return
		case "Left", "h":
			ch.focusChat(false)
			return
		case "Right":
			key = "l"
		}
	}
	if key == "l" && ch.panelTabsAvailable() {
		return
	}
	if key == "Esc" || key == "q" && m.review != taskScope {
		switch {
		case m.review != "":
			m.review = ""
			m.share = nil
			m.scroll = 0
		case m.picker != nil && m.picker.task != nil:
			m.picker.task = nil
		case m.picker != nil:
			m.picker = nil
		default:
			ch.closeTasks()
		}
		return
	}
	var card direct.TaskCard
	if m.notes && len(m.rows) > 0 && m.shared.Goal == "" {
		card = m.rows[m.index]
	}
	if key == "?" && m.picker == nil && m.review == "" {
		m.review = taskHelp
		return
	}
	if m.picker != nil {
		p := m.picker
		if p.motion(key, 0) {
			return
		}
		if p.task == nil {
			if key == "Enter" {
				p.draftTask(card.Text)
			}
		} else if key == "y" {
			c.confirmHandoff(card)
		}
		return
	}
	if m.review == taskScope {
		switch k.Key() {
		case tcell.KeyRune:
			if len(m.share.scope) < 128 {
				m.share.scope += key
			}
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			if r := []rune(m.share.scope); len(r) > 0 {
				m.share.scope = string(r[:len(r)-1])
			}
		case tcell.KeyEnter:
			if m.share.scope == "" {
				m.share.scope = "."
			}
			if !board.ValidScope(m.share.scope) {
				m.notice = "Use a relative label or ."
				return
			}
			m.review = taskPublish
		}
		return
	}
	if m.review != "" {
		switch key {
		case "j", "Down":
			m.scroll++
		case "k", "Up":
			m.scroll = max(0, m.scroll-1)
		case "y":
			switch m.review {
			case taskDelete:
				if m.save(d, 0, func(b *direct.TaskBoard) {
					b.Cards = slices.DeleteFunc(b.Cards, func(x direct.TaskCard) bool { return x.ID == card.ID })
				}) {
					m.review = ""
				}
			case taskPublish:
				m.publish(d, card)
			}
		}
		return
	}
	switch key {
	case "F", "A", "C":
		m.openFolders(d, key)
	case "S":
		c.openChats("")
	case "P":
		m.notes = !m.notes
		m.first, m.manual, m.shared, m.hits, m.order = 0, false, direct.WorkRef{}, nil, nil
		if m.notes && len(m.rows) == 0 {
			m.notice = "No private notes · n to write"
		}
	case "B":
		m.openWork(d, direct.WorkRef{}, 0)
	case "L":
		if card.ID != 0 && !m.manual && card.Work == (direct.WorkRef{}) {
			m.openWork(d, direct.WorkRef{}, card.ID)
		} else {
			m.notice = "Select an unlinked card first"
		}
	case "PgDn":
		m.manual = true
		m.first += 5
	case "PgUp":
		m.manual = true
		m.first = max(0, m.first-5)
	case "j", "Down", "k", "Up", "Home", "g", "End", "G":
		m.moveTarget(key)
	case "n":
		ch.writeIdea()
	case "c":
		text := ch.draft.GetText()
		if strings.TrimSpace(text) == "" {
			m.notice = "No unsent draft · n private note"
			return
		}
		if m.add(d, text, "") {
			ch.newDraft()
		}
	case "w":
		text := ""
		if ch.run != nil {
			text = ch.run.prompt
		} else if len(ch.turns) > 0 {
			text = ch.turns[len(ch.turns)-1].Prompt
		}
		if text == "" {
			m.notice = "No current or previous request"
			return
		}
		session := d.session.ID
		if session == "ephemeral" {
			session = ""
		}
		if m.add(d, text, session) {
			m.notice = "Saved request · chat and files unchanged"
		}
	default:
		if m.shared.Goal != "" {
			if key == "Enter" && !m.manual {
				m.openWork(d, m.shared, 0)
			}
			return
		}
		if card.ID == 0 {
			return
		}
		if m.manual {
			m.notice = "Select a note · ↑↓ or click"
			return
		}
		switch key {
		case "m":
			if card.Work.Valid() {
				m.openWork(d, card.Work, 0)
				if m.work != nil {
					c.discussWork()
				}
				return
			}
			c.openManager(ch.menu.wasEditing, card.Text)
		case "e":
			m.edit(card.ID, card.Text)
		case "v":
			m.review = taskDetails
		case "x":
			m.review = taskDelete
		case "s":
			if card.Work.Valid() {
				m.notice = "Already shared · Enter opens work · v shows ID"
				return
			}
			b := d.selectedBoard()
			if b == nil || b.client == nil || b.problem != "" {
				m.notice = "Open a workspace in Center first"
				return
			}
			if len(card.Text) > 512 || strings.ContainsAny(card.Text, "\n\t") {
				m.notice = "Share one line up to 512 bytes"
				return
			}
			m.share = &shareGoal{link: b.client, address: b.address, actor: b.actor}
			m.review = taskScope
		case "p", "d":
			state := direct.Parked
			if key == "d" {
				state = direct.Done
			}
			m.save(d, card.ID, func(b *direct.TaskBoard) { b.Card(card.ID).State = state })
		case "r":
			c.resumeCard(card)
		case "Enter":
			if card.Work.Valid() {
				m.openWork(d, card.Work, 0)
				return
			}
			if ch.draft.GetTextLength() != 0 || len(d.batch.parts) > 0 || d.stopping {
				m.notice = "Save draft (c) or finish grouping first"
				return
			}
			if !m.save(d, card.ID, func(b *direct.TaskBoard) {
				if old := b.Focused(); old != nil {
					old.State = direct.Parked
				}
				next := b.Card(card.ID)
				next.State = direct.Focus
				if next.Session == "" && d.session.ID != "ephemeral" {
					next.Session = d.session.ID
				}
			}) {
				return
			}
			ch.closeTasks()
			ch.editing = true
			ch.draft.SetText(card.Text, true)
			c.notice = fmt.Sprintf("Focus #%d · draft only · Enter to send", card.ID)
		case "t":
			if !handoffReady(d.board) {
				m.notice = "Finish the open Center action first"
				return
			}
			p := &center{options: d.board.options}
			rows, err := p.actors()
			if err != nil {
				m.notice = "Could not list teams"
				return
			}
			p.rows = slices.DeleteFunc(rows, func(row centerRow) bool { return !row.canRun })
			if len(p.rows) == 0 {
				m.notice = "No registered one-shot model Actors"
				return
			}
			m.picker = p
		}
	}
}

// Pin the exact board during review. Center can change independently;
// neither a new selection nor a stale private edit may redirect a post.
func (m *taskMenu) publish(d *harnessView, card direct.TaskCard) {
	target := m.share
	if current := d.selectedBoard(); current == nil || current.problem != "" || current.client != target.link || current.address != target.address || current.actor != target.actor {
		m.notice = "Board changed · Esc and review again"
		return
	}
	// Lock the card before publishing. The Board and private store are
	// independent: preserve the returned ID even if the second write fails.
	var mark board.Mark
	updated, err := d.tasks.Update(m.board.Revision, func(b *direct.TaskBoard) error {
		x := b.Card(card.ID)
		if x == nil || *x != card || card.Work.Valid() {
			return errors.New("Card changed · reopen to refresh")
		}
		var err error
		mark, err = target.link.PublishWork(target.address, target.scope, card.Text)
		if err != nil {
			return err
		}
		x.Work = workReference(target.link, target.address, target.actor, mark.GoalID)
		return nil
	})
	if err != nil && mark.GoalID == "" {
		m.notice = err.Error()
		return
	}
	if err != nil {
		m.notice = "Published #" + mark.GoalID + " · link not saved · L relink"
	} else {
		m.show(updated, card.ID)
		m.notice = "Shared #" + mark.GoalID + " · Enter opens work"
	}
	m.review = ""
	m.share = nil
	m.scroll = 0
	b := d.board
	if b.client == target.link && b.chat == nil && b.task == nil && b.editor == nil && !b.confirm && !b.detail && !b.help && b.filter == "" {
		b.tab = workTab
		b.rows = []centerRow{{id: mark.GoalID}}
		b.cursor = 0
		b.refresh()
	}
}

func handoffReady(board *center) bool {
	return board != nil && board.chat == nil && board.task == nil && board.editor == nil && !board.confirm && !board.help && !board.pasting && board.problem == ""
}

// Only a fresh y on the pinned target runs a task. The dashboard owns the
// result and cancellation, independently of partner model/session changes.
func (c *center) confirmHandoff(card direct.TaskCard) {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	p := m.picker
	if !handoffReady(d.board) {
		m.notice = "Finish the open Center action first"
		return
	}
	store := d.tasks
	target := p.task.destination
	// Refuse to send a stale brief if another terminal edited it during review.
	b, err := store.Update(m.board.Revision, func(b *direct.TaskBoard) error {
		x := b.Card(card.ID)
		if x == nil || *x != card {
			return errors.New("card changed · reopen to refresh")
		}
		x.State, x.Handoff = direct.Sent, target+" · submitted"
		return nil
	})
	if err != nil {
		m.notice = err.Error()
		return
	}
	sent := *b.Card(card.ID)
	p.task.onFinish = func(status string) {
		current, err := store.Load()
		if err == nil && current.Card(sent.ID) != nil && *current.Card(sent.ID) == sent {
			var updated direct.TaskBoard
			updated, err = store.Update(current.Revision, func(b *direct.TaskBoard) error {
				x := b.Card(sent.ID)
				x.Handoff = target + " · " + status
				if status != "succeeded" {
					x.State = direct.Parked
				}
				return nil
			})
			// Only advance a menu that saw the same version. Never replace a
			// concurrent editor's text or silently accept another terminal's edits.
			if err == nil && d.tasks == store && d.taskTab != nil {
				view := d.taskTab
				if view.board.Revision == current.Revision {
					view.show(updated, view.rows[view.index].ID)
				}
			}
		}
		c.notice = fmt.Sprintf("Task #%d · %s · See Center for reply", sent.ID, status)
		if err != nil {
			c.notice += " · board not updated"
		}
	}
	p.startTask()
	d.board.task = p.task
	m.picker = nil
	m.show(b, card.ID)
	ch.closeTasks()
	c.notice = fmt.Sprintf("Task #%d submitted · See Center for status or cancellation", card.ID)
}

func (c *center) drawTasks(s tcell.Screen, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	ch := c.chat
	m := ch.direct.taskTab
	normal := tcell.StyleDefault
	title := "◆  Board"
	if ch.direct.session.ID == "ephemeral" {
		title = "◆  Board · ideas in memory only"
	}
	if ch.run != nil {
		title += " · working"
	}
	if !ch.direct.panelOpen || !ch.movableInput() {
		put(1, accent, title)
	}
	if m.nav != nil {
		c.drawChats(put, accent, warning, x, width, h)
		return
	}
	if m.browser != nil && m.work == nil {
		c.drawFolders(put, accent, x, width, h)
		return
	}
	if m.notice != "" {
		put(2, warning, m.notice)
	}
	if m.work != nil {
		c.drawWork(s, put, accent, warning, x, width, h)
		return
	}
	if m.editor != nil {
		label := "Private note"
		if m.editingID != 0 {
			label = fmt.Sprintf("Edit #%d", m.editingID)
		}
		put(3, accent, label)
		m.editor.SetRect(x, 4, width, h-7)
		m.editor.Draw(s)
		put(h-3, normal, "Private · never sends")
		escape := "Esc cancel"
		if m.newIdea {
			escape = "Esc normal"
		}
		c.controlsRow(put, x, h-2, width, "Enter save", "Enter", escape, "Esc", "New line", "newline")
		return
	}
	if p := m.picker; p != nil {
		if p.task != nil {
			p.drawTask(put, accent, width, h)
			c.controlsRow(put, x, h-2, width, "y send · uses account", "y", "Esc back", "Esc")
			if m.notice != "" {
				put(2, warning, m.notice)
			}
			return
		}
		put(3, accent, fmt.Sprintf("Hand off #%d · card text only", m.rows[m.index].ID))
		p.pageSize = h - 7
		first := max(0, p.cursor-p.pageSize+1)
		for i := first; i < min(len(p.rows), first+p.pageSize); i++ {
			row := p.rows[i]
			style, mark := normal, "  "
			if i == p.cursor {
				style, mark = accent, "› "
			}
			put(4+i-first, style, mark+row.team.Display()+" / "+row.title+" · "+row.tag)
		}
		c.controlsRow(put, x, h-2, width, "Enter review", "Enter", "Esc back", "Esc", "↑", "Up", "↓", "Down")
		return
	}
	if m.review != "" {
		var card direct.TaskCard
		if len(m.rows) > 0 {
			card = m.rows[m.index]
		}
		text := m.review
		switch m.review {
		case taskDetails:
			text = fmt.Sprintf("#%d · %s", card.ID, card.State)
			if r := card.Work; r.Valid() {
				text += fmt.Sprintf("\nShared #%s · %s via %s · %s\n%s", r.Goal, r.Team, r.Actor, r.Project, r.Workspace)
			}
			if card.Session != "" {
				text += "\nChat · " + card.Session
				if card.Turn > 0 {
					text += fmt.Sprintf(" · turn %d", card.Turn)
				}
			}
			if card.Handoff != "" {
				text += "\nLast handoff · " + card.Handoff
			}
			text += "\n\n" + card.Text
		case taskDelete:
			text += "\n\n" + card.Text
		case taskHelp:
			text = "↑↓ Enter or click a task to open it. B lists shared tasks. Inside a task: l link this chat privately, r return to a linked chat.\n\nP show/hide private notes · n write · c save draft · w bookmark a chat turn\nL link a note to a task · Enter open linked task or draft · p park · d done · r resume chat\nv details · e edit · x delete · m discuss with Manager\ns review sharing a note · t review sending to an Actor"
			if ch.direct.workspace != nil {
				text = "S chats · F folder tree · C changes · A activity. Select a file or turn, L to review a private link. Enter on ↳ opens work. Esc returns. In work: t one turn · E inspect, resume or unlink.\n\n" + text
			}
		case taskScope:
			text += "\n\n" + m.share.scope + "▏\n\nEmpty means . (whole board)"
		case taskPublish:
			target := m.share
			text += fmt.Sprintf("\n%s · %s (%s)\nProject %s · scope %s\nWorkspace %s\n\nVisible to board readers and watches. No run.\n\n%s", target.actor, target.link.team.Display(), target.link.team.ID, target.address.Project, target.scope, target.address.WorkspaceID, card.Text)
		}
		lines := wrapCenter(strings.ReplaceAll(text, "\t", "  "), width)
		m.scroll = min(m.scroll, max(0, len(lines)-(h-6)))
		for i, row := range lines[m.scroll:min(len(lines), m.scroll+h-6)] {
			put(3+i, normal, row)
		}
		switch m.review {
		case taskDelete:
			c.controlsRow(put, x, h-2, width, "y delete", "y", "Esc back", "Esc")
		case taskPublish:
			c.controlsRow(put, x, h-2, width, "y share", "y", "Esc back", "Esc", "↑", "Up", "↓", "Down")
		case taskScope:
			c.controlsRow(put, x, h-2, width, "Enter review", "Enter", "Esc back", "Esc")
		default:
			c.controlsRow(put, x, h-2, width, "Esc back", "Esc", "↑", "Up", "↓", "Down")
		}
		return
	}
	if m.notice == "" {
		hint := "PgUp/Dn · scroll"
		if ch.menu == nil {
			hint = "Hover or click to focus"
		}
		// Open sessions are not necessarily working or registered Actors.
		if n := len(ch.direct.localSessions); n > 0 {
			hint = fmt.Sprintf("%d open chat", n)
			if n > 1 {
				hint += "s"
			}
			hint += " · local"
		}
		if ch.direct.workspace != nil && !m.notes {
			if ch.direct.presenceFailed {
				hint = "Presence unavailable"
			} else if len(ch.direct.localSessions) == 0 {
				hint = "Checking open chats…"
			}
			hint = strings.TrimSuffix(hint, " · local") + " · private"
		}
		if ch.direct.session.ID == "ephemeral" {
			hint = "memory only · " + hint
		}
		put(2, normal.Dim(true), hint)
	}
	m.drawOverview(ch, put, accent, warning, width, h-7)
	if ch.direct.workspace != nil && !m.notes {
		c.controlsRow(put, x, h-3, width, "F tree", "folders:F", "C changes", "folders:C", "A activity", "folders:A", "S chats", "chats")
	}
	label := "P notes"
	if m.notes {
		label = "P hide notes"
	}
	if ch.menu == nil {
		c.controlsRow(put, x, h-2, width, "Open tasks", "focusBoard", "Private notes", "showNotes", "Hide", "hide")
		return
	}
	if m.notes {
		note := "n write note"
		if ch.pausedIdea != nil {
			note = "n resume note"
		}
		c.controlsRow(put, x, h-4, width, label, "P", note, "n", "L link", "L", "w bookmark", "w")
	} else {
		if m.shared.Goal != "" && !m.manual {
			c.controlsRow(put, x, h-4, width, "Enter open", "Enter", "↑", "Up", "↓", "Down", label, "P")
		} else {
			c.controlsRow(put, x, h-4, width, label, "P", "n write note", "n")
		}
	}
	if m.shared.Goal != "" && !m.manual {
		if m.notes {
			c.controlsRow(put, x, h-3, width, "Enter open task", "Enter", "↑", "Up", "↓", "Down")
		}
		c.controlsRow(put, x, h-2, width, "Esc chat", "Esc", "? help", "?")
	} else if m.notes && len(m.rows) > 0 && !m.manual {
		if m.rows[m.index].Work.Valid() {
			c.controlsRow(put, x, h-3, width, "Enter open work", "Enter", "r resume chat", "r")
		} else {
			c.controlsRow(put, x, h-3, width, "Enter draft", "Enter", "s share", "s", "t team", "t", "r resume", "r")
		}
		c.controlsRow(put, x, h-2, width, "v view", "v", "e edit", "e", "p park", "p", "d done", "d", "x delete", "x", "m Manager", "m", "?", "?")
	} else {
		c.controlsRow(put, x, h-2, width, "Esc chat", "Esc", "? help", "?")
	}

}
