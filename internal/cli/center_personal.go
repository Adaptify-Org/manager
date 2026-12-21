package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"

	"manager/internal/direct"
)

// The Manager can talk while the worker is occupied. Only the UI owns this
// view; the isolated responder receives one frozen, explicitly reviewed input.
type managerView struct {
	goldfish                  *direct.Goldfish
	work                      *workPane
	provider                  *direct.PersonalManager
	actor                     *direct.PersonalManager
	memory                    direct.ManagerMemory
	draft                     *tview.TextArea
	review                    direct.ManagerReview
	pending                   chan direct.ManagerReply
	cancel                    context.CancelFunc
	cancelled, forget, normal bool
	attached, notice, unsaved string
	earlier                   []string
	cursor, selected, scroll  int
}

func (ch *centerChat) managerView() *managerView {
	if ch.menu != nil {
		return ch.menu.manager
	}
	return nil
}

func managerDraft(hint string) *tview.TextArea {
	d := tview.NewTextArea().SetMaxLength(chatLimit).SetTextStyle(tcell.StyleDefault).SetPlaceholder(hint)
	d.SetBackgroundColor(tcell.ColorDefault)
	d.Focus(nil)
	return d
}
func (c *center) openManager(editing bool, attachment string) {
	ch := c.chat
	d := ch.direct
	if d.personal == nil {
		c.notice = "Personal Manager needs a configured GoHand model"
		return
	}
	memory, err := d.personal.Load()
	if err != nil {
		c.notice = err.Error()
		return
	}
	v := &managerView{actor: d.personal, memory: memory, attached: attachment, selected: max(0, len(memory.Suggestions)-1)}
	v.draft = managerDraft("Ask your Manager…")
	// Only already displayed requests from this chat. Do not copy model replies,
	// shell activity, unsent drafts, or another session into the candidate list.
	remember := func(text string) {
		if strings.TrimSpace(text) != "" && len(text) <= direct.TaskLimit && len(v.earlier) < 64 {
			v.earlier = append(v.earlier, text)
		}
	}
	if ch.run != nil {
		for i := len(d.progress) - 1; i >= 0; i-- {
			if d.progress[i].user {
				remember(d.progress[i].text)
			}
		}
		remember(ch.run.prompt)
	}
	for i := len(ch.turns) - 1; i >= 0 && len(v.earlier) < 64; i-- {
		parts := strings.Split(ch.turns[i].Prompt, "\n\nYou (while working): ")
		for j := len(parts) - 1; j >= 0 && len(v.earlier) < 64; j-- {
			remember(parts[j])
		}
	}
	ch.menu = &chatMenu{manager: v, wasEditing: editing}
	ch.editing = false
}

func (ch *centerChat) managerStatus() string {
	d := ch.direct
	status := "Worker idle"
	switch {
	case d.stopping:
		status = "Worker stopping"
	case d.signIn != nil:
		status = "Worker waiting for sign-in"
	case d.clarify != nil:
		status = "Worker waiting for user clarification"
	case ch.run != nil:
		status = "Worker running"
	case ch.failure != "":
		status = "Worker turn interrupted or failed"
	}
	if d.board != nil && d.board.result() != nil {
		status += "; one Center handoff running"
	}
	if d.question != nil {
		status += "; an Actor question is waiting"
	}
	if d.team != nil {
		// Use only the status grant already accepted for this provider. No
		// workspace text, Actor messages, board notes or task descriptions.
		status += "\nSelected team status: " + d.team.panelText(d.ctx)
	}
	return status
}

func (v *managerView) writing() bool {
	return !(v.goldfish != nil && v.unsaved != "") && !v.normal && v.pending == nil && v.review.Text() == "" && !v.forget
}
func (v *managerView) stop() {
	if v.pending != nil {
		v.cancel()
		<-v.pending
		v.pending = nil
	}
}
func (v *managerView) finish(reply direct.ManagerReply) {
	v.cancel()
	v.cancel = nil
	v.pending = nil
	r := v.review
	v.review = direct.ManagerReview{}
	v.scroll = 0
	if v.cancelled {
		v.notice = "Cancelled · draft kept"
		return
	}
	if reply.Err != nil {
		v.notice = reply.Err.Error()
		return
	}
	if v.goldfish != nil {
		v.unsaved = reply.Text
		v.notice = "Not saved · no tools"
		return
	}
	next, err := v.actor.Remember(r, reply)
	if err != nil {
		v.unsaved = reply.Text
		v.notice = "Not saved · " + err.Error()
		return
	}
	v.memory = next
	v.selected = max(0, len(next.Suggestions)-1)
	v.unsaved = ""
	v.attached = ""
	v.cursor = 0
	v.draft.SetText("", true)
	v.notice = "Private · no tools"
	if reply.Input > 0 {
		v.notice = fmt.Sprintf("%d in · %d out · no tools", reply.Input, reply.Output)
	}
}

func (c *center) managerKey(k *tcell.EventKey) {
	ch := c.chat
	v := ch.managerView()
	key := k.Key()
	if v.pending != nil {
		if key == tcell.KeyCtrlC || key == tcell.KeyEscape {
			v.cancelled = true
			v.cancel()
			v.notice = "Cancelling…"
		}
		return
	}
	if key == tcell.KeyPgUp || key == tcell.KeyPgDn {
		delta := 5
		if key == tcell.KeyPgDn {
			delta = -5
		}
		if v.review.Text() != "" || v.goldfish != nil {
			delta = -delta
		}
		v.scroll = max(0, v.scroll+delta)
		return
	}
	if key == tcell.KeyEscape || key == tcell.KeyCtrlC {
		if v.review.Text() != "" || v.forget {
			v.review = direct.ManagerReview{}
			v.forget = false
			v.scroll = 0
			v.notice = ""
			return
		}
		if key == tcell.KeyEscape && !v.normal && v.goldfish == nil {
			v.normal = true
			return
		}
		if v.work != nil {
			ch.direct.keepWork(workDraft{ref: v.work.ref, kind: "private"}, v.draft.GetText())
			ch.menu = &chatMenu{wasEditing: ch.menu.wasEditing, tasks: ch.direct.taskTab}
			return
		}
		ch.editing = ch.menu.wasEditing
		ch.menu = nil
		return
	}
	if g := v.goldfish; g != nil && v.unsaved != "" {
		switch key {
		case tcell.KeyUp:
			v.scroll = max(0, v.scroll-1)
		case tcell.KeyDown:
			v.scroll++
		case tcell.KeyRune:
			if k.Rune() == 's' {
				if err := g.Keep(v.draft.GetText(), v.unsaved); err != nil {
					v.notice = err.Error()
					return
				}
				ch.editing = ch.menu.wasEditing
				ch.menu = nil
				c.notice = "Goldfish review saved beside TASK.md"
			}
		}
		return
	}
	if v.normal {
		switch {
		case key == tcell.KeyRune && k.Rune() == 'i':
			v.normal = false
		case key == tcell.KeyUp || key == tcell.KeyRune && k.Rune() == 'k':
			v.scroll++
		case key == tcell.KeyDown || key == tcell.KeyRune && k.Rune() == 'j':
			v.scroll = max(0, v.scroll-1)
		}
		return
	}
	if v.forget {
		if key == tcell.KeyRune && k.Rune() == 'y' {
			memory, err := v.actor.Forget(v.memory)
			if err != nil {
				v.notice = err.Error()
			} else {
				v.memory = memory
				v.selected = 0
				v.unsaved = ""
				v.notice = "Local Manager memory cleared"
			}
			v.forget = false
		}
		return
	}
	if v.review.Text() != "" {
		if key == tcell.KeyUp {
			v.scroll = max(0, v.scroll-1)
			return
		}
		if key == tcell.KeyDown {
			v.scroll++
			return
		}
		if key != tcell.KeyRune || k.Rune() != 'y' || k.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != 0 {
			return
		}
		if v.work != nil {
			if err := v.checkWork(ch.direct); err != nil {
				v.review = direct.ManagerReview{}
				v.notice = err.Error()
				return
			}
		}
		if g := v.goldfish; g != nil {
			if err := g.Check(); err != nil {
				v.notice = err.Error()
				v.review = direct.ManagerReview{}
				return
			}
		}
		ctx, cancel := context.WithTimeout(ch.direct.ctx, 4*time.Minute)
		out := make(chan direct.ManagerReply, 1)
		v.pending = out
		v.cancel = cancel
		v.cancelled = false
		actor, r := v.actor, v.review
		go func() { out <- actor.Ask(ctx, r) }()
		return
	}
	v.notice = ""
	v.scroll = 0
	if v.goldfish != nil && key != tcell.KeyEnter && key != tcell.KeyCtrlJ {
		v.draft.InputHandler()(k, nil)
		return
	}
	switch key {
	case tcell.KeyEnter:
		if strings.TrimSpace(v.draft.GetText()) == "" {
			v.notice = "Type a question first"
			return
		}
		var r direct.ManagerReview
		var err error
		if v.goldfish != nil {
			r, err = v.goldfish.Review(v.draft.GetText())
		} else if w := v.work; w != nil {
			if err = v.checkWork(ch.direct); err == nil {
				r, err = v.memory.ReviewWork(v.draft.GetText(), w.goals[w.index].GoalRevision, v.attached)
			}
		} else {
			r, err = v.memory.Review(v.draft.GetText(), ch.managerStatus(), v.attached)
		}
		if err != nil {
			v.notice = err.Error()
			return
		}
		v.review = r
	case tcell.KeyCtrlR:
		if w := v.work; w != nil {
			v.attached = workExcerpt(w.goals[w.index])
			return
		}
		v.cursor = (v.cursor + 1) % (len(v.earlier) + 1)
		v.attached = ""
		if v.cursor > 0 {
			v.attached = v.earlier[v.cursor-1]
		}
	case tcell.KeyCtrlU:
		v.cursor = 0
		v.attached = ""
	case tcell.KeyCtrlK:
		if n := len(v.memory.Suggestions); n > 0 {
			v.selected = (v.selected + n - 1) % n
		}
	case tcell.KeyCtrlD:
		if len(v.memory.Suggestions) > 0 {
			state, err := v.actor.Dismiss(v.memory, v.selected)
			if err != nil {
				v.notice = err.Error()
				return
			}
			v.memory = state
			v.selected = max(0, len(state.Suggestions)-1)
		}
	case tcell.KeyCtrlP:
		if len(v.memory.Suggestions) == 0 {
			return
		}
		if v.draft.GetTextLength() != 0 || v.attached != "" {
			v.notice = "Finish your question first"
			return
		}
		text := v.memory.Suggestions[v.selected]
		editing := ch.menu.wasEditing
		c.openTasks()
		if ch.menu.tasks != nil {
			ch.menu.wasEditing = editing
			ch.menu.tasks.edit(0, text)
			ch.menu.tasks.notice = "Review private idea · Enter to pin"
		}
	case tcell.KeyCtrlX:
		v.forget = true
	case tcell.KeyCtrlJ:
		v.draft.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), nil)
	default:
		v.draft.InputHandler()(k, nil)
	}
}

func (c *center) drawManager(s tcell.Screen, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	ch := c.chat
	v := ch.managerView()
	normal := tcell.StyleDefault
	if v.goldfish != nil {
		put(1, accent, "Goldfish · fresh · "+ch.direct.session.Model)
		if v.pending != nil {
			put(3, normal, "Reviewing · no tools or chat history")
			put(h-2, warning, "Ctrl-C cancel")
			return
		}
		text := v.review.Text()
		if v.unsaved != "" {
			text = v.unsaved
		}
		if text == "" {
			put(3, normal, "Only this TASK.md and your question.")
			put(4, normal, "No Desk, history, tools or links.")
			put(h-6, warning, v.notice)
			v.draft.SetRect(x, h-5, width, 2)
			v.draft.Draw(s)
			put(h-2, accent, "Enter preview · Esc back")
			return
		}
		if v.unsaved == "" {
			put(2, warning, "Uses your account · review before sending")
			put(h-2, accent, "y send · ↑↓ scroll · Esc edit")
		} else {
			put(2, warning, v.notice)
			put(h-2, accent, "s save .md · ↑↓ scroll · Esc discard")
		}
		lines := wrapCenter(strings.ReplaceAll(text, "\t", "  "), width)
		height := max(1, h-6)
		v.scroll = min(v.scroll, max(0, len(lines)-height))
		for i, t := range lines[v.scroll:min(len(lines), v.scroll+height)] {
			put(3+i, normal, t)
		}
		return
	}
	if v.work != nil {
		put(1, accent, "Private Manager · #"+v.work.ref.Goal+" · "+ch.direct.session.Model)
	} else {
		put(1, accent, "Personal Manager · "+ch.direct.session.Model)
	}
	if v.pending != nil {
		put(3, accent, "Thinking · no tools")
		put(h-2, warning, "Ctrl-C stops Manager only")
		if v.cancelled {
			put(4, warning, v.notice)
		}
		return
	}
	if v.forget {
		put(3, warning, "Clear Manager history and notes?")
		put(4, normal, "Board and worker chat stay intact.")
		put(h-2, accent, "y clear · Esc back")
		return
	}
	if v.review.Text() != "" {
		put(2, warning, "Review · uses your account")
		lines := wrapCenter(strings.ReplaceAll(v.review.Text(), "\t", "  "), width)
		height := h - 6
		v.scroll = min(v.scroll, max(0, len(lines)-height))
		for i, t := range lines[v.scroll:min(len(lines), v.scroll+height)] {
			put(3+i, normal, t)
		}
		put(h-3, normal, "↑↓ scroll · saves Q&A locally")
		c.controlsRow(put, x, h-2, width, "y send", "y", "Esc edit", "Esc")
		return
	}
	hint := "Private · no tools · Esc back"
	if ch.direct.session.ID == "ephemeral" {
		hint = "Memory only · no tools · Esc back"
	}
	if v.notice != "" {
		hint = v.notice
	}
	put(2, warning, hint)
	var lines []string
	add := func(t string) { lines = append(lines, wrapCenter(strings.ReplaceAll(t, "\t", "  "), width)...) }
	if len(v.memory.Exchanges) == 0 {
		add("What should we keep in view?")
		if len(v.earlier) == 0 {
			add("Your worker chat stays separate.")
		}
		if len(v.earlier) > 0 && v.attached == "" {
			add("")
			add("Earlier in chat · not attached")
			for i, request := range v.earlier[:min(len(v.earlier), 3)] {
				preview := strings.Join(strings.Fields(request), " ")
				add(fmt.Sprintf(" %d  %s", i+1, runewidth.Truncate(preview, width-4, "…")))
			}
		}
	}
	for _, e := range v.memory.Exchanges {
		if e.Intent != 0 {
			add(fmt.Sprintf("r%d · You · %s", e.Intent, e.Question))
		} else {
			add("You · " + e.Question)
		}
		add("Manager · " + e.Reply)
		add("")
	}
	if v.unsaved != "" {
		add("Not saved · " + v.unsaved)
	}
	if n := len(v.memory.Suggestions); n > 0 {
		add(fmt.Sprintf("◆ Keep in view · %d/%d", v.selected+1, n))
		add(v.memory.Suggestions[v.selected])
	}
	if v.attached != "" {
		label := "Board card"
		if v.work != nil {
			label = "Work excerpt · selected only"
		}
		if v.cursor > 0 {
			label = fmt.Sprintf("Chat request %d/%d", v.cursor, len(v.earlier))
		}
		add("↳ Attached · " + label)
		add(strings.Join(strings.Fields(v.attached), " "))
	}
	height := h - 9
	v.scroll = min(v.scroll, max(0, len(lines)-height))
	end := len(lines) - v.scroll
	for i, t := range lines[max(0, end-height):end] {
		put(3+i, normal, t)
	}
	v.draft.SetRect(x, h-6, width, 2)
	v.draft.Draw(s)
	if v.normal {
		s.HideCursor()
		put(h-3, normal.Dim(true), "↑ ↓ history · draft kept")
		c.controlsRow(put, x, h-2, width, "i write", "i", "Esc chat", "Esc")
		return
	}
	if v.work != nil {
		put(h-4, normal, "Ctrl-R excerpt · Ctrl-U detach")
	} else if v.attached != "" {
		put(h-4, normal, "Ctrl-R older · Ctrl-U detach")
	} else if len(v.memory.Suggestions) > 0 {
		put(h-4, accent, "^R attach  ^K next  ^P pin  ^D drop")
	} else {
		if len(v.earlier) > 0 {
			put(h-4, normal, "Ctrl-R attach an earlier request")
		}
	}
	put(h-3, normal.Dim(true), "PgUp/Dn history · Ctrl-X clear")
	c.controlsRow(put, x, h-2, width, "Enter review", "Enter", "Esc normal", "Esc")
}

func (v *managerView) checkWork(d *harnessView) error {
	if v.provider != d.personal || d.taskTab == nil || d.taskTab.work != v.work {
		return fmt.Errorf("Partner changed · draft kept")
	}
	if err := v.work.refresh(d, true); err != nil {
		return err
	}
	mem, err := v.actor.Load()
	if err != nil || mem.Revision != v.memory.Revision {
		return fmt.Errorf("History changed · reopen to review")
	}
	return nil
}

// A fresh work discussion starts with only this objective. Ctrl-R deliberately
// adds a small revision-labelled selection; Ctrl-U detaches it all.
func (c *center) discussWork() {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	w := m.work
	if err := w.refresh(d, true); err != nil {
		m.notice = err.Error()
		return
	}
	if d.personal == nil {
		m.notice = "Private discussion needs a configured model"
		return
	}
	if d.workStores == nil {
		d.workStores = map[direct.WorkRef]*direct.PersonalManager{}
	}
	actor := d.workStores[w.ref]
	if actor == nil {
		actor = d.personal.ForWork(w.ref)
		if actor == nil {
			m.notice = "Work unavailable"
			return
		}
		d.workStores[w.ref] = actor
	}
	memory, err := actor.Load()
	if err != nil {
		m.notice = err.Error()
		return
	}
	g := w.goals[w.index]
	v := &managerView{work: w, actor: actor, provider: d.personal, memory: memory, selected: max(0, len(memory.Suggestions)-1), attached: fmt.Sprintf("#%s r%d · %s · %s", g.GoalID, g.GoalRevision, g.State, g.Text)}
	v.draft = tview.NewTextArea().SetMaxLength(chatLimit).SetTextStyle(tcell.StyleDefault).SetPlaceholder("Ask privately · no Board post…").SetText(d.workDrafts[workDraft{ref: w.ref, kind: "private"}], true)
	v.draft.SetBackgroundColor(tcell.ColorDefault)
	v.draft.Focus(nil)
	ch.menu = &chatMenu{manager: v, wasEditing: ch.menu.wasEditing}
	ch.editing = false
}
