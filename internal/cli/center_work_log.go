package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func (d *harnessView) resetWorkStore() {
	if d.workspace == nil {
		return
	}
	d.workStore = d.session.WorkStore()
	d.links = direct.WorkLog{}
	d.linksErr = nil
	d.recents = nil
}

func (d *harnessView) privateWork() bool {
	return d.workspace != nil && d.workStore != nil && d.actorLease == nil && !d.session.Owned() && d.session.ID != "ephemeral" && d.session.Mode != "Private Git copy"
}

func (d *harnessView) loadLinks() bool {
	if !d.privateWork() {
		return false
	}
	d.links, d.linksErr = d.workStore.Load()
	return d.linksErr == nil
}

// A lookup is local to the currently selected registration and reader. Never
// use a stored association to choose a Board, change scope or grant access.
func (d *harnessView) onBoard(ref direct.WorkRef) bool {
	b := d.selectedBoard()
	return d.privateWork() && b != nil && b.client != nil && b.problem == "" && ref == workReference(b.client, b.address, b.actor, ref.Goal)
}

func (m *taskMenu) goalTitle(ref direct.WorkRef) string {
	for _, g := range m.live.view.Goals {
		if g.GoalID == ref.Goal {
			return g.Text
		}
	}
	return "#" + ref.Goal
}

func (m *taskMenu) chatGoals(d *harnessView, id string) []direct.WorkRef {
	var refs []direct.WorkRef
	add := func(ref direct.WorkRef) {
		if d.onBoard(ref) && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	for _, card := range m.rows {
		if card.Session == id && card.Work.Valid() {
			add(card.Work)
		}
	}
	for _, e := range d.links.Entries {
		if e.Session == id && e.Path == "" {
			add(e.Work)
		}
	}
	return refs
}

func (m *taskMenu) openLinked(d *harnessView, ref direct.WorkRef) {
	if !d.onBoard(ref) {
		m.notice = "Open the matching Board first"
		return
	}
	m.openWork(d, ref, 0)
	if m.work != nil {
		m.shared = ref
		m.manual = false
		m.nav = nil
		m.browser = nil
	}
}

func workTime(t time.Time) string {
	if t.IsZero() {
		return "time unknown"
	}
	return t.Local().Format("2006-01-02 15:04:05 MST")
}
func shortResult(r direct.WorkResult) string {
	status := r.Status
	if status == "exit" {
		status = fmt.Sprintf("exit %d", r.Exit)
	}
	return r.Tool + " · " + status
}
func workResult(r direct.WorkResult) string {
	return fmt.Sprintf("%s · step %d · %s", shortResult(r), r.Step, workTime(r.At))
}

func (d *harnessView) sourceEntry() direct.WorkEntry {
	e := direct.WorkEntry{Session: d.session.ID, Directory: d.workspace.root.dir, Scope: d.workStore.Scope(), At: time.Now()}
	if v := d.workspace.view; v != nil && v.problem == "" {
		e.Branch = v.branch
		if v.linked {
			e.Branch = "worktree · " + e.Branch
		}
	}
	return e
}

func (d *harnessView) attemptState(e direct.WorkEntry) string {
	if e.Attempt != "started" {
		return e.Attempt
	}
	if d.activeAttempt != 0 && e.ID == d.activeAttempt && e.Session == d.session.ID {
		return "in turn"
	}
	return "outcome unknown"
}

func (d *harnessView) describeEntry(e direct.WorkEntry) string {
	var b strings.Builder
	if e.Path != "" {
		fmt.Fprintf(&b, "Linked file · %q\n", e.Path)
		if e.Code != "" {
			fmt.Fprintf(&b, "Git observed %s · %s\n", e.Code, workTime(e.At))
		} else {
			fmt.Fprintf(&b, "Tree · %s\n", workTime(e.At))
		}
	} else {
		switch e.Attempt {
		case "":
			if e.Turn == 0 {
				fmt.Fprintf(&b, "Chat bookmark · %s\n", workTime(e.At))
			} else {
				fmt.Fprintf(&b, "Linked turn · added %s\n", workTime(e.At))
			}
		case "started":
			fmt.Fprintf(&b, "Attempt · %s · %s\n", d.attemptState(e), workTime(e.At))
		default:
			fmt.Fprintf(&b, "Attempt · %s · %s\n", e.Attempt, workTime(e.At))
		}
		fmt.Fprintf(&b, "Chat %s", e.Session)
		if e.Turn > 0 {
			fmt.Fprintf(&b, " · turn %d", e.Turn)
		}
		b.WriteByte('\n')
	}
	b.WriteString(folderLabel(e.Directory))
	if e.Branch != "" {
		b.WriteString(" · " + folderLabel(e.Branch))
	}
	b.WriteByte('\n')
	if e.Omitted > 0 {
		fmt.Fprintf(&b, "%d earlier shell results omitted\n", e.Omitted)
	}
	for _, r := range e.Results {
		fmt.Fprintf(&b, "Observed · %s\n", workResult(r))
	}
	return b.String()
}

func (w *workPane) entries(d *harnessView) []direct.WorkEntry {
	if !d.onBoard(w.ref) {
		return nil
	}
	var list []direct.WorkEntry
	for _, e := range slices.Backward(d.links.Entries) {
		if e.Work == w.ref {
			list = append(list, e)
		}
	}
	return list
}

func (w *workPane) linkSummary(d *harnessView) string {
	if !d.onBoard(w.ref) {
		return ""
	}
	if d.linksErr != nil {
		return "Private links unavailable · R retry\n"
	}
	list := w.entries(d)
	if len(list) == 0 {
		return "C link a change · E private activity\n"
	}
	var s strings.Builder
	fmt.Fprintf(&s, "Private · E inspect %d · not verified\n", len(list))
	for i, e := range list {
		if i >= 6 {
			fmt.Fprintf(&s, "+%d more\n", len(list)-i)
			break
		}
		fmt.Fprintf(&s, "r%d · ", e.Intent)
		if e.Intent != w.goals[w.index].GoalRevision {
			s.WriteString("earlier · ")
		}
		if e.Path != "" {
			label := "linked " + strings.TrimSpace(e.Code+" "+folderLabel(e.Path))
			if e.Directory != d.workspace.root.dir {
				label += " · " + folderLabel(filepath.Base(e.Directory)) + "/"
			}
			s.WriteString(label + "\n")
			continue
		}
		kind := e.Attempt
		if kind == "" {
			kind = "linked"
		} else if kind == "started" {
			kind = d.attemptState(e)
		}
		who := e.Session[:min(8, len(e.Session))]
		if e.Session == d.session.ID {
			who = "This chat"
		}
		fmt.Fprintf(&s, "%s · %s", who, kind)
		if e.Turn > 0 {
			fmt.Fprintf(&s, " · turn %d", e.Turn)
		}
		s.WriteByte('\n')
		if n := len(e.Results); n != 0 {
			fmt.Fprintf(&s, "  ↳ observed %s\n", workResult(e.Results[n-1]))
		}
	}
	return s.String()
}

// Keep the selected private item stable even when another terminal appends.
type linkReview struct {
	entries         []direct.WorkEntry
	revision, index int
	removing        bool
}

func (m *taskMenu) inspectEntries(d *harnessView) {
	w := m.work
	if err := w.refresh(d, false); err != nil {
		m.notice = err.Error()
		return
	}
	if !d.loadLinks() {
		m.notice = "Private links unavailable"
		return
	}
	list := w.entries(d)
	if len(list) == 0 {
		m.notice = "No links · C files · A turns"
		return
	}
	w.details = &linkReview{entries: list, revision: d.links.Revision}
	m.scroll = 0
}
func (c *center) entryKey(key string, mods tcell.ModMask) {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	w := m.work
	v := w.details
	e := v.entries[v.index]
	switch key {
	case "Esc", "q":
		if v.removing {
			v.removing = false
		} else {
			w.details = nil
		}
		m.scroll = 0
	case "Left", "h", "Right", "l":
		if v.removing {
			return
		}
		delta := 1
		if key == "Left" || key == "h" {
			delta = -1
		}
		v.index = (v.index + len(v.entries) + delta) % len(v.entries)
		m.scroll = 0
	case "j", "Down":
		m.scroll++
	case "k", "Up":
		m.scroll = max(0, m.scroll-1)
	case "u":
		v.removing = true
		m.scroll = 0
	case "y", "r":
		if mods&(tcell.ModAlt|tcell.ModCtrl) != 0 || (key == "y") != v.removing {
			return
		}
		if err := w.refresh(d, true); err != nil {
			m.notice = err.Error()
			return
		}
		if !d.onBoard(e.Work) || !d.loadLinks() || d.links.Revision != v.revision {
			m.notice = "Links changed · reopen E"
			return
		}
		if v.removing {
			updated, err := d.workStore.Remove(e, v.revision)
			if err != nil {
				m.notice = err.Error()
				return
			}
			d.links = updated
			w.details = nil
			m.scroll = 0
			m.notice = "Unlinked · source unchanged"
			return
		}
		if e.Path != "" || e.Turn == 0 && e.Attempt != "" {
			return
		}
		if e.Scope != d.workStore.Scope() {
			m.notice = "Resume in original folder and mode"
			return
		}
		c.resumeCard(direct.TaskCard{Session: e.Session, Turn: e.Turn})
	}
}

func (c *center) entryView(put func(int, tcell.Style, string), x, width, h int) (string, string) {
	d := c.chat.direct
	w := d.taskTab.work
	v := w.details
	e := v.entries[v.index]
	title := fmt.Sprintf("Private %d/%d · #%s r%d", v.index+1, len(v.entries), e.Work.Goal, e.Intent)
	text := d.describeEntry(e) + "\nObservations do not verify work."
	if e.Intent != w.goals[w.index].GoalRevision {
		text = "Earlier objective\n" + text
	}
	if v.removing {
		text = "Remove this private association? Files, chat and shared task stay intact.\n\n" + text
		c.controlsRow(put, x, h-2, width, "y unlink", "y", "Esc cancel", "Esc")
	} else {
		c.controlsRow(put, x, h-3, width, "← previous", "h", "→ next", "l", "↑", "Up", "↓", "Down")
		resume := ""
		if e.Path == "" && (e.Turn > 0 || e.Attempt == "") {
			resume = "r source"
		}
		c.controlsRow(put, x, h-2, width, "Esc back", "Esc", "u unlink", "u", resume, "r")
	}
	return title, text
}

// A work action has its own draft and confirmation. It is not a sticky
// setting on a chat. Ordinary turns (including a queued next turn) never
// inherit a task, even if the same chat has exactly one bookmark.
type privateAttempt struct {
	store                           *direct.WorkStore
	entry                           direct.WorkEntry
	model, connection, mode, prompt string
	tool                            string
	step                            int
}

func (ch *centerChat) canStartWork() bool {
	d := ch.direct
	return d.privateWork() && !ch.pendingTurn() && !d.stopping && ch.pendingReview() == "" && len(d.commands) == 0 && d.session.Pending() == 0 && d.link == nil && d.question == nil && ch.draft.GetTextLength() == 0 && d.session.Model != ""
}

func (m *taskMenu) previewAttempt(d *harnessView, text string) {
	w := m.work
	g := w.goals[w.index]
	if !d.onBoard(w.ref) || g.State != "open" {
		m.notice = "Open an active task in a personal chat"
		return
	}
	// The ordinary composer can interpret attachment tokens. A Board
	// objective is data; never let a shared line select a local image.
	if strings.Contains(g.Text, "@image:") || strings.Contains(text, "@image:") {
		m.notice = "No image tokens in task turns"
		return
	}
	e := d.sourceEntry()
	e.Work = w.ref
	e.Intent = g.GoalRevision
	e.Attempt = "started"
	prompt := fmt.Sprintf("Task #%s r%d (Board objective, context only): %q\n\n%s", g.GoalID, g.GoalRevision, g.Text, text)
	a := &privateAttempt{store: d.workStore, entry: e, model: d.session.Model, connection: d.session.Connection, mode: d.session.Mode, prompt: prompt}
	w.attempt = a
	w.preview = fmt.Sprintf("Send one turn to this private chat?\n%s · %s · %s\n%s · %s\nUses this account and existing tools, possibly multiple calls. Live shell can edit files. No Board post or Actor. Links this turn and shell statuses privately. Steering during the turn is part of it.\n\n%s", a.model, a.connection, a.mode, e.Session, folderLabel(e.Directory), prompt)
	m.editor = nil
	m.scroll = 0
}

func (c *center) confirmAttempt() {
	ch := c.chat
	m, d := ch.menu.tasks, ch.direct
	w := m.work
	a := w.attempt
	if a == nil || !ch.canStartWork() || a.store != d.workStore || d.session.ID != a.entry.Session || d.session.Model != a.model || d.session.Connection != a.connection || d.session.Mode != a.mode || !d.onBoard(a.entry.Work) || a.entry.Work != w.ref || d.workspace.root.dir != a.entry.Directory {
		m.notice = "Chat changed or busy · Esc to review"
		return
	}
	if err := w.refresh(d, true); err != nil {
		m.notice = err.Error()
		return
	}
	if d.sourceEntry().Branch != a.entry.Branch {
		m.notice = "Branch changed · Esc to review"
		return
	}
	a.entry.At = time.Now()
	l, err := a.store.Add(a.entry)
	if err != nil {
		m.notice = err.Error()
		return
	}
	a.entry.ID = l.NextID
	d.links = l
	d.linksErr = nil
	d.keepWork(w.key(), "")
	m.work = nil
	m.shared = w.ref
	m.scroll = 0
	ch.closeTasks()
	ch.sendHarness(a.prompt)
	ch.run.attempt = a
	d.activeAttempt = a.entry.ID
}

func (a *privateAttempt) observe(u direct.Update, now time.Time) {
	if u.ToolDone && a.tool != "" {
		a.entry.Observe(a.step, a.tool, now, u)
		a.tool = ""
	}
	if u.Call != nil {
		a.step++
		a.tool = ""
		if u.Call.Name == "shell" {
			a.tool = direct.WorkTool(u.Call.Input)
		}
	}
}

func (ch *centerChat) finishAttempt(ev harnessEvent) {
	a := ch.run.attempt
	d := ch.direct
	d.activeAttempt = 0
	switch {
	case errors.Is(ev.err, context.Canceled):
		a.entry.Attempt = "interrupted"
	case ev.err != nil || ev.answer == "":
		a.entry.Attempt = "failed"
	default:
		a.entry.Attempt = "returned"
		a.entry.Turn = len(ch.turns)
	}
	l, err := a.store.Finish(a.entry)
	if err != nil {
		ch.signatureNotice = "Private result not saved · check Board"
		if d.taskTab != nil {
			d.taskTab.notice = ch.signatureNotice
		}
		return
	}
	d.links = l
	d.linksErr = nil
	d.scanSessions()
}

func (m *taskMenu) previewLink(d *harnessView) {
	w := m.work
	e := w.attach
	g := w.goals[w.index]
	e.Work = w.ref
	e.Intent = g.GoalRevision
	w.mode = "link"
	w.preview = fmt.Sprintf("Link privately to #%s r%d?\n%s\n%s / %s via %s\n\n%s\nNo file content, chat text or command saved. No share or run.", g.GoalID, g.GoalRevision, g.Text, w.link.team.Display(), w.addr.Project, w.reader, d.describeEntry(*e))
	m.scroll = 0
}

func (m *taskMenu) confirmLink(d *harnessView) {
	w := m.work
	e := w.attach
	if e == nil || !d.onBoard(e.Work) || e.Work != w.ref || d.workStore.Scope() != e.Scope || d.session.ID != e.Session || d.workspace.root.dir != e.Directory {
		m.notice = "Source changed · reopen"
		return
	}
	if err := w.refresh(d, true); err != nil {
		m.notice = err.Error()
		return
	}
	if e.Path != "" && (d.workspace.view == nil || !d.workspace.view.matches(*e) || e.Branch != d.sourceEntry().Branch) {
		m.notice = "File observation changed · reopen"
		return
	}
	l, err := d.workStore.Add(*e)
	if err != nil {
		m.notice = err.Error()
		return
	}
	d.links, d.linksErr = l, nil
	w.attach = nil
	w.mode = ""
	w.preview = ""
	m.scroll = 0
	m.shared = w.ref
	m.notice = "Linked privately · E inspect"
}

func (v *checkoutView) matches(e direct.WorkEntry) bool {
	if e.Code != "" {
		return v.problem == "" && slices.Contains(v.changes, pathChange{e.Code, e.Path})
	}
	for _, item := range v.tree[filepath.Dir(e.Path)].entries {
		if item.Name() == filepath.Base(e.Path) && !item.IsDir() {
			return true
		}
	}
	return false
}
