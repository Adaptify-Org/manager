package cli

import (
	"fmt"

	"manager/internal/direct"
)

// A link is a private bookmark in this chat's existing task store. Do not
// attach history, derive a shared claim, or grant any tool to a model.
func (m *taskMenu) linkedChat(d *harnessView) (direct.TaskCard, int) {
	var selected direct.TaskCard
	distinct := map[string]bool{}
	for _, card := range m.rows {
		if card.Work != m.work.ref || card.Session == "" || distinct[card.Session] {
			continue
		}
		distinct[card.Session] = true
		if selected.ID == 0 || card.Session == d.session.ID {
			selected = card
		}
	}
	if d.privateWork() {
		for _, e := range m.work.entries(d) {
			if e.Path != "" || e.Turn == 0 && e.Attempt != "" || e.Scope != d.workStore.Scope() || distinct[e.Session] {
				continue
			}
			distinct[e.Session] = true
			if selected.Session == "" || e.Session == d.session.ID {
				selected = direct.TaskCard{Work: e.Work, Session: e.Session, Turn: e.Turn}
			}
		}
	}
	return selected, len(distinct)
}

func (m *taskMenu) reviewWorkChat(d *harnessView) {
	if d.actorLease != nil || d.session.ID == "" || d.session.ID == "ephemeral" {
		m.notice = "Use a saved personal chat"
		return
	}
	if card, _ := m.linkedChat(d); card.Session == d.session.ID {
		m.notice = "Already linked to this chat"
		return
	}
	w := m.work
	if err := w.refresh(d, true); err != nil {
		m.notice = err.Error()
		return
	}
	g := w.goals[w.index]
	w.mode = "bookmark"
	w.preview = fmt.Sprintf("Link this chat to the task?\n\n%s\n%s / %s · #%s r%d\n\nPrivate bookmark only. No messages shared, no Actor started. Resume with the original model and connection.", g.Text, w.link.team.Display(), w.addr.Project, g.GoalID, g.GoalRevision)
	m.scroll = 0
}

func (m *taskMenu) saveWorkChat(d *harnessView) bool {
	w := m.work
	ref := w.ref
	if !ref.Valid() || d.actorLease != nil || d.session.ID == "" || d.session.ID == "ephemeral" {
		m.notice = "Chat unavailable"
		return false
	}
	// New personal bookmarks share the revision-aware index across
	// modes; older card bookmarks remain readable without migration.
	if d.privateWork() && d.onBoard(ref) {
		e := d.sourceEntry()
		e.Work = ref
		e.Intent = w.goals[w.index].GoalRevision
		l, err := d.workStore.Add(e)
		if err != nil {
			m.notice = err.Error()
			return false
		}
		d.links, d.linksErr = l, nil
		m.shared = ref
		m.notice = "Chat linked privately"
		return true
	}
	ok := m.save(d, m.board.NextID+1, func(b *direct.TaskBoard) {
		b.NextID++
		b.Cards = append(b.Cards, direct.TaskCard{ID: b.NextID, Text: w.goals[w.index].Text, State: direct.Idea, Session: d.session.ID, Work: ref})
	})
	if ok {
		m.shared = ref
		m.notice = "Chat linked privately"
	}
	return ok
}

func (c *center) resumeCard(card direct.TaskCard) {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	if card.Session == "" {
		m.notice = "No chat bookmark · w saves a turn"
		return
	}
	if card.Session != d.session.ID && (ch.pendingTurn() || ch.draft.GetTextLength() != 0 || len(d.commands) > 0 || d.session.Pending() != 0 || ch.pausedIdea != nil || len(d.workDrafts) > 0 || d.link != nil || ch.pendingReview() != "" || d.actorLease != nil || d.stopping) {
		m.notice = "Finish pending work or save drafts first"
		return
	}
	if card.Session != d.session.ID {
		// Use the ordinary locked, provider-bound switch. A locked or stale
		// target must not dismiss the picker or fall back to another chat.
		if err := ch.switchHarness(card.Session, false); err != nil {
			m.notice = err.Error()
			return
		}
		c.notice = "Session " + d.session.ID
	}
	m.work = nil
	m.nav = nil
	ch.closeTasks()
	ch.editing = true
	c.jumpToIdea(card)
}
