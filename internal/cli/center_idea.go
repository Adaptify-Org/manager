package cli

import (
	"fmt"
	"strings"
	"time"

	"manager/internal/direct"
)

// A temporary selection belongs only to the chat that painted it. Never
// read the system clipboard, terminal pane, or neighboring board for /save.
type ideaClip struct {
	text    string
	turn    int
	expires time.Time
}

func (a *terminalApp) clipIdea(text string) {
	if a.active != a.partner || a.partner == nil || a.mouse.firstRow != 0 {
		return
	}
	ch := a.partner.chat
	if ch.menu != nil || ch.inspect != nil || ch.dialog().title != "" {
		return
	}
	_, top, _, bottom := a.mouse.bounds()
	w, _ := a.frame.Size()
	if p, ok := a.partner.panel(w); ok && (a.mouse.x0 < p.left || a.mouse.x0 >= p.right-2) {
		return
	}
	if top < 3 || bottom >= 3+a.partner.pageSize || ch.scroll+bottom-3 >= len(ch.lines) {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	turn := ch.lines[ch.scroll+top-3].turn
	if ch.lines[ch.scroll+bottom-3].turn != turn {
		turn = 0
	}
	ch.clip = ideaClip{text: text, turn: turn, expires: time.Now().Add(45 * time.Second)}
	a.feedback = "Copied · Ctrl-S save idea"
}

func (c *center) saveIdea(selection bool) {
	ch := c.chat
	clip := ch.clip
	if !selection || clip.text == "" || time.Now().After(clip.expires) {
		n := len(ch.turns)
		if n == 0 {
			c.notice = "Select chat text or wait for a reply"
			return
		}
		clip = ideaClip{text: ch.turns[n-1].Reply, turn: n}
	}
	if len(clip.text) > direct.TaskLimit {
		c.notice = "Select a shorter passage · 16 KiB max"
		return
	}
	c.openTasks()
	if ch.menu == nil {
		return
	}
	ch.clip = ideaClip{}
	m := ch.menu.tasks
	m.edit(0, clip.text)
	m.sourceTurn = clip.turn
	m.sourceSession = ch.direct.session.ID
	if m.sourceSession == "ephemeral" || m.sourceSession == "" {
		m.sourceSession = ""
		m.sourceTurn = 0
	}
	m.notice = "From chat · edit before saving"
}

func (c *center) jumpToIdea(card direct.TaskCard) {
	ch := c.chat
	if ch.direct.session.ID != card.Session || card.Turn <= 0 {
		return
	}
	if card.Turn > len(ch.turns) {
		c.notice = "Source turn unavailable"
		return
	}
	ch.jumpTurn = card.Turn
	c.notice = fmt.Sprintf("Source · turn %d", card.Turn)
}
