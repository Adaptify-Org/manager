// A chat is local to this terminal and one exact conversation target.
// Opening the composer does not invoke a provider or create a live session.
// Satisfies: S2.7.3.
package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
	"github.com/rivo/uniseg"

	"manager/internal/driver"
	"manager/internal/project"
	"manager/runtime"
)

type chatKey struct {
	work          bool
	teamID, actor string
	address       runtime.InboxAddress
}

type chatTurn struct {
	boardEvent                    bool
	updates                       []string
	Prompt, Reply, Model, Process string
	Signature                     int
}

type chatLine struct {
	source string // original message, shared by all its wrapped rows
	turn   int
	runs   []chatSpan
	text   string
	style  tcell.Style
}

// Keep the same passage at the top through successive width changes. Count
// non-space bytes because wrapping can add indentation or drop spaces.
type readingAnchor struct{ turn, offset, row int }

func (l chatLine) readingSize() int {
	count := func(text string) int { return len(text) - strings.Count(text, " ") }
	n := count(l.text)
	for _, span := range l.runs {
		n += count(span.text)
	}
	return n
}

func (ch *centerChat) readingPosition() *readingAnchor {
	if ch.direct == nil || ch.direct.follow || ch.scroll <= 0 || ch.scroll >= len(ch.lines) {
		return nil
	}
	if prior := ch.reading; prior != nil && prior.row == ch.scroll {
		return prior
	}
	a := &readingAnchor{turn: ch.lines[ch.scroll].turn}
	for i := ch.scroll - 1; i >= 0 && ch.lines[i].turn == a.turn; i-- {
		a.offset += ch.lines[i].readingSize()
	}
	return a
}

func (a *readingAnchor) find(lines []chatLine) int {
	remaining := a.offset
	for i, line := range lines {
		if line.turn != a.turn {
			continue
		}
		remaining -= line.readingSize()
		if remaining < 0 {
			return i
		}
	}
	return -1
}

type centerChat struct {
	pausedIdea      *tview.TextArea // unfinished private Board input, never a chat message
	reading         *readingAnchor
	clip            ideaClip
	jumpTurn        int
	direct          *harnessView
	inspect         *signatureView
	adapt           bool
	signatureNotice string
	sentSignature   partnerSignature
	mustChoose      bool
	skillHint       string
	profile         string
	models          []driver.ModelChoice
	model           driver.ModelChoice
	menu            *chatMenu
	sessionID, peer string
	split           bool
	diff            *workDiff
	key             chatKey
	team            project.Project
	revision        uint64
	link            *boardLink
	session         *runtime.Session
	release         func()
	turns           []chatTurn
	draft           *tview.TextArea
	editing, reset  bool
	literalSlash    bool // // explicitly starts a literal message
	scroll          int
	run             *centerTask
	started         time.Time
	failure         string
	progress        chan string
	lines           []chatLine
	width, bottom   int
	visibleMessage  string // original source at the last painted reading position
	historyLines    []chatLine
	historyCount    int
	showReply       bool
}

func (c *center) initialChat() error {
	if c.client != nil {
		return nil
	}
	if c.options.global && len(c.options.args) == 0 {
		pref, err := readCenterPreference()
		if err != nil {
			c.notice = "Cannot read saved partner · choose an actor"
			return nil
		}
		if pref.Team != "" {
			c.launchPreference(pref)
			return nil
		}
	}
	explicit := len(c.options.args) == 1
	for i, r := range c.rows {
		if !r.canRun {
			continue
		}
		if explicit {
			if r.title != c.options.args[0] {
				continue
			}
		} else if r.team.Name != "native" || r.team.Kind() != "named" || r.title != "claude" || r.driver != "claude-code" || (r.tag != "ready" && r.tag != "online") {
			continue
		}
		c.cursor = i
		c.openChat()
		return nil
	}
	if explicit {
		return errors.New("select a registered model actor that does not require a workspace")
	}
	return nil
}

func (c *center) openChat() {
	row := c.selected()
	team, actor, rev := row.team, row.title, row.revision
	if c.client != nil {
		team, actor, rev = c.client.team, c.actor, c.client.revision
	}
	key := chatKey{teamID: team.ID, actor: actor, address: c.address, work: c.work}
	if c.chats == nil {
		c.chats = make(map[chatKey]*centerChat)
	}
	if c.chats[key] == nil {
		ch := &centerChat{key: key, team: team, revision: rev, link: c.client}
		if key.work {
			if err := ch.beginWork(rand.Text()); err != nil {
				c.notice = err.Error()
				return
			}
		}
		ch.loadModels()
		ch.preferredModel()
		ch.newDraft()
		c.chats[key] = ch
	}
	c.chat = c.chats[key]
	c.chat.editing = true
}

func (c *center) closeChats() {
	for _, ch := range c.chats {
		ch.close()
	}
}

func (ch *centerChat) close() {
	if ch.diff != nil && ch.diff.done != nil {
		ch.diff.cancel()
		<-ch.diff.done
		ch.diff = nil
	}
	if ch.run != nil {
		ch.run.stopAndWait()
	}
	if ch.release != nil {
		ch.release()
		ch.release = nil
	}
}

func (c *center) chatResult() <-chan runtime.TaskResponse {
	if c.chat == nil || c.chat.run == nil {
		return nil
	}
	return c.chat.run.done
}

func (c *center) chatProgress() <-chan string {
	if c.chat == nil {
		return nil
	}
	return c.chat.progress
}

func (ch *centerChat) startSession() error {
	var host *runtime.Host
	var box *runtime.Inbox
	if ch.link != nil {
		host, box = ch.link.host, ch.link.Inbox
	} else {
		var err error
		host, err = open(ch.team)
		if err != nil {
			return errors.New("registry_unavailable")
		}
	}
	id := ch.sessionID
	if id == "" {
		id = rand.Text()
	}
	session, err := host.SessionAt(ch.key.actor, id, ch.revision, box)
	if err != nil {
		return err
	}
	release, err := markSession(ch.team.Dir, ch.key.actor, id)
	if err != nil {
		return errors.New("session_unavailable")
	}
	ch.sessionID, ch.release, ch.session = id, release, session
	return nil
}

const partnerGuide = "Be my thinking partner. Use the conversation to distinguish exploration from requests to act. " +
	"Offer independent judgment. Check important assumptions, including your own, against evidence that could disprove them. " +
	"Agreement alone is not permission to make changes. On a clear request, proceed within scope using granted tools. " +
	"If ambiguity would materially change the work, ask a focused question. Distinguish proposals from completed work."

func (ch *centerChat) send() {
	if ch.mustChoose {
		return
	}
	if ch.direct != nil {
		ch.stageMessage()
		return
	}
	text := ch.draft.GetText()
	if strings.TrimSpace(text) == "" || ch.run != nil {
		return
	}
	if ch.release == nil {
		var err error
		if ch.key.work {
			ch.release, err = markSession(ch.team.Dir, ch.key.actor, ch.sessionID)
		} else {
			err = ch.startSession()
		}
		if err != nil {
			ch.failure = "session_unavailable"
			if !ch.key.work {
				ch.failure = err.Error()
			}
			return
		}
	}
	sig, err := ch.signature()
	if err != nil {
		ch.signatureNotice = ""
		ch.failure = "signature_unavailable"
		return
	}
	input := map[string]string{"prompt": text, "system": sig.system}
	if ch.skillHint != "" {
		input["skill_hint"] = ch.skillHint
	}
	req := map[string]any{"version": 1, "request_id": "center-" + rand.Text(), "input": input}
	if ch.model.Alias != "" {
		req["engine"] = ch.model.Alias
	}
	if ch.split {
		req["allow_split"] = true
		ch.split = false
	}
	if ch.link != nil {
		req["project"] = ch.key.address.Project
		req["workspace_id"] = ch.key.address.WorkspaceID
		req["scope"] = "."
	}
	data, err := json.Marshal(req)
	if err != nil {
		ch.failure = "invalid_request"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan runtime.TaskResponse, 1)
	ch.run = &centerTask{prompt: text, cancel: cancel, done: done, status: "Waiting"}
	ch.sentSignature, ch.signatureNotice = sig, ""
	ch.skillHint = "" // one attempt, including cancellations and failures
	ch.started = time.Now()
	ch.failure, ch.editing, ch.scroll = "", false, 1<<20
	session := ch.session
	ch.lines = nil
	progress := make(chan string, 1)
	ch.progress = progress
	go func() {
		done <- session.Turn(ctx, bytes.NewReader(data), func(kind, value string) {
			if kind == "tool" {
				select {
				case progress <- value:
				default:
				}
			}
		})
	}()
}

func (ch *centerChat) finish(res runtime.TaskResponse) {
	prompt := ch.run.prompt
	ch.run.finish(res)
	if res.Status == "succeeded" {
		model := res.Model
		if model == "" {
			model = ch.model.Model
		}
		ch.turns = append(ch.turns, chatTurn{Prompt: prompt, Reply: ch.run.reply, Model: model, Process: res.ProcessID, Signature: ch.sentSignature.log.current().Number})
		ch.adaptAfter(ch.run.reply, res.ProcessID)
		if len(ch.turns) > 16 {
			ch.turns[0] = chatTurn{}
			ch.turns = ch.turns[1:]
		}
		ch.newDraft()
		ch.showReply = true
	} else {
		ch.failure = res.Error
		if ch.failure == "" {
			ch.failure = res.Status
		}
	}
	ch.run, ch.lines, ch.progress = nil, nil, nil
	ch.editing = true
	ch.scroll = 1 << 20
}

const chatLimit = 16 << 10

func (ch *centerChat) newDraft() {
	ch.literalSlash = false
	ch.draft = tview.NewTextArea().SetMaxLength(chatLimit).SetTextStyle(tcell.StyleDefault).SetPlaceholder("Message " + ch.key.actor + "…").SetPlaceholderStyle(tcell.StyleDefault.Dim(true))
	ch.draft.SetBackgroundColor(tcell.ColorDefault)
	if ch.direct != nil {
		ch.draft.SetChangedFunc(ch.direct.batch.delay)
	}
	ch.draft.Focus(nil)
}

// A copied local command may include a final line break. Strip it only
// for a single command, never as an Enter key or as part of a larger draft.
func localCommandPaste(query string) (string, bool) {
	line := strings.TrimRight(query, "\r\n")
	if len(line) > 140 || strings.ContainsAny(line, "\r\n\t") {
		return query, false
	}
	return line, chatSetting(line) || line == "update" || line == "reply" || line == "connect" || strings.HasPrefix(line, "connect ")
}

// A bracketed paste is one edit, even when it contains newlines or normal-mode commands.
func (c *center) chatInput(ev tcell.Event) bool {
	ch := c.chat
	if p, ok := ev.(*tcell.EventPaste); ok {
		c.pasting = p.Start()
		c.pendingG, c.count = false, 0
		if v := ch.managerView(); !c.pasting && v != nil {
			if v.writing() {
				text := string(c.paste)
				if c.invalidPaste || len(text)+v.draft.GetTextLength() > chatLimit {
					v.notice = "Paste exceeds 16 KiB"
				} else {
					v.draft.PasteHandler()(text, nil)
				}
			}
		} else if !c.pasting && ch.menu != nil && ch.menu.tasks != nil {
			m := ch.menu.tasks
			if m.editor != nil {
				text := string(c.paste)
				if c.invalidPaste || len(text)+m.editor.GetTextLength() > chatLimit {
					m.notice = "Paste rejected · 16 KiB limit"
				} else {
					m.editor.PasteHandler()(text, nil)
				}
			}
		} else if !c.pasting && ch.direct != nil && ch.menu != nil {
			// Paste only filters the menu; it cannot confirm a change.
			query := ch.menu.query + string(c.paste)
			if line, ok := localCommandPaste(query); ok && !c.invalidPaste && ch.menu.providerIDs == nil && ch.direct.sessions == nil {
				ch.menu.query, ch.menu.index = line, 0
			} else if !c.invalidPaste && !strings.ContainsAny(query, "\r\n\t") && len(query) <= 518 &&
				(ch.menu.providerIDs != nil || ch.direct.sessions == nil && strings.HasPrefix(query, "model ")) {
				ch.menu.query, ch.menu.index = query, 0
			}
		} else if !c.pasting && ch.editing {
			text := string(c.paste)
			query, slash := strings.CutPrefix(text, "/")
			line, local := localCommandPaste(query)
			if !c.invalidPaste && ch.direct != nil && ch.draft.GetTextLength() == 0 && slash && local {
				ch.openCommands()
				ch.menu.query = line
			} else if !c.invalidPaste && ch.direct != nil && ch.draft.GetTextLength() == 0 &&
				slash && !strings.ContainsAny(text, "\r\n\t") && len(text) <= 519 &&
				(text == "/terminal" || text == "/login" || text == "/retry" || strings.HasPrefix(text, "/model ") || ch.pendingTurn() && queueableCommand(text[1:])) {
				ch.openCommands()
				ch.menu.query = text[1:]
			} else if c.invalidPaste || len(text)+ch.draft.GetTextLength() > chatLimit {
				c.notice = "Paste rejected · 16 KiB limit"
			} else {
				ch.draft.PasteHandler()(text, nil)
			}
		}
		c.paste, c.invalidPaste = nil, false
		return true
	}
	k, ok := ev.(*tcell.EventKey)
	if !ok {
		return false
	}
	if c.pasting {
		if !ch.editing && (ch.direct == nil || ch.menu == nil) {
			return true
		}
		r := k.Rune()
		switch {
		case len(c.paste) >= chatLimit:
			c.invalidPaste = true
			return true
		case k.Key() == tcell.KeyEnter || k.Key() == tcell.KeyCtrlJ:
			r = '\n'
		case k.Key() == tcell.KeyTab:
			r = '\t'
		case k.Key() != tcell.KeyRune || !unicode.IsPrint(r):
			c.invalidPaste = true
			return true
		}
		c.paste = append(c.paste, r)
		return true
	}
	if ch.managerView() != nil {
		c.managerKey(k)
		return true
	}
	if box := ch.dialog(); box.title != "" && k.Key() != tcell.KeyCtrlC {
		c.dialogKey(k, box)
		return true
	}
	if ch.previewQuestion() && k.Key() == tcell.KeyEscape {
		ch.direct.deferred = true
	}
	if ch.direct != nil && ch.menu == nil && ch.inspect == nil && k.Key() == tcell.KeyEnter && (!ch.editing || ch.previewQuestion()) {
		if name := ch.pendingReview(); name != "" {
			c.harnessCommand(name, ch.editing)
			return true
		}
	}
	if k.Key() == tcell.KeyCtrlG && ch.direct != nil && ch.menu == nil && ch.inspect == nil {
		d := ch.direct
		switch {
		case d.clarify != nil && !d.stopping:
			ch.reviewClarification()
		case d.signIn != nil && !d.stopping:
			ch.reviewSignIn(ch.editing)
		case d.question != nil && !d.question.answering:
			ch.reviewQuestion(ch.editing)
		default:
			c.reviewVersions("versions", ch.editing)
		}
		return true
	}
	if k.Key() == tcell.KeyCtrlS && ch.direct != nil && ch.menu == nil && ch.inspect == nil {
		c.saveIdea(true)
		return true
	}
	if k.Key() == tcell.KeyCtrlC {
		if ch.direct != nil && (ch.menu != nil || ch.inspect != nil) && ch.pendingTurn() {
			if ch.menu != nil && ch.menu.tasks != nil {
				ch.direct.taskTab = nil
			}
			ch.menu = nil
			ch.inspect = nil
			ch.editing = true
		}
		if d := ch.direct; d != nil && ch.run == nil && len(d.batch.parts) > 0 {
			text := d.batch.take()
			d.clearCommands()
			if draft := ch.draft.GetText(); draft != "" {
				text += "\n" + draft
			}
			ch.draft.SetText(text, true)
			ch.editing = true
			c.notice = "Send cancelled · restored to draft"
			return true
		}
		return false
	}
	c.notice = ""
	if ch.reset {
		ch.reset = false
		if k.Key() == tcell.KeyRune && k.Rune() == 'y' {
			ch.close()
			c.chat = nil
			delete(c.chats, ch.key)
			c.openChat()
		}
		return true
	}
	if ch.menu != nil || !ch.editing {
		return false
	}
	if ch.direct != nil && k.Key() == tcell.KeyTab {
		text := ch.draft.GetText()
		_, start, end := ch.draft.GetSelection()
		if start == end && end == len(text) {
			i := strings.LastIndexAny(text, " \t\n") + 1
			if token, ok := strings.CutPrefix(text[i:], "@"); ok {
				prefix := "@"
				if path, img := strings.CutPrefix(token, "image:"); img {
					prefix += "image:"
					token = path
				}
				matches := ch.direct.session.Complete(token)
				if len(matches) == 1 {
					ch.draft.SetText(text[:i]+prefix+matches[0], true)
				} else if len(matches) > 1 {
					c.notice = strings.Join(matches[:min(len(matches), 5)], " · ")
				} else {
					c.notice = "No matching paths"
				}
			}
		}
		return true
	}
	// Restored or edited commands must not reach the model.
	if ch.direct != nil && !ch.literalSlash && k.Key() == tcell.KeyEnter {
		if name, ok := strings.CutPrefix(ch.draft.GetText(), "/"); ok && (name == "update" || chatSetting(name)) {
			ch.newDraft()
			ch.openCommands()
			ch.menu.query = name
			return false // let the normal menu handler process this Enter
		}
	}
	if d := ch.direct; d != nil && (ch.run != nil || len(d.batch.parts) > 0) {
		switch k.Key() {
		case tcell.KeyEnter:
			if ch.draft.GetTextLength() > 0 && d.batch.bytes+ch.draft.GetTextLength() > chatLimit {
				c.notice = "Group exceeds 16 KiB · send the current group first"
				return true
			}
			if ch.run != nil && strings.Contains(ch.draft.GetText(), "@image:") {
				c.notice = "Attach images after the current turn"
				return true
			}
		case tcell.KeyUp:
			if ch.draft.GetTextLength() == 0 {
				ch.recallMessage()
				return true
			}
		}
	}
	if k.Key() == tcell.KeyRune && k.Rune() == '/' && ch.draft.GetTextLength() == 0 {
		ch.openCommands()
		return true
	}
	switch k.Key() {
	case tcell.KeyEscape:
		if ch.inspect != nil && ch.inspect.live {
			ch.focusChat(false)
		}
		ch.editing = false
	case tcell.KeyEnter:
		ch.send()
	case tcell.KeyCtrlJ:
		ch.draft.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	default:
		ch.draft.InputHandler()(k, nil)
	}
	return true
}

func (c *center) chatKey(key string) bool {
	ch := c.chat
	if ch.direct != nil && !ch.editing && (ch.inspect == nil || ch.inspect.live) {
		if key == "Right" {
			key = "l"
		}
		if key == "Left" {
			key = "h"
		}
		if key == "h" && ch.inspect != nil {
			ch.focusChat(false)
			return false
		}
		if key == "l" {
			if ch.inspect == nil && ch.direct.panelOpen {
				if m := ch.direct.taskTab; m != nil {
					ch.menu = &chatMenu{tasks: m}
				} else {
					ch.openInspector()
				}
			}
			return false
		}
		if key == "h" && ch.inspect == nil {
			return false
		}
	}
	if ch.inspect != nil {
		if ch.direct != nil && !ch.inspect.live && key == "Left" {
			key = "h"
		}
		if ch.inspect.live && key == "r" && ch.direct.usage.visible {
			ch.reviewPlans()
			return false
		}
		if ch.inspect.live && ch.direct.panelTab() == agentTab && key == "d" {
			ch.direct.agentDetails = !ch.direct.agentDetails
			return false
		}
		if ch.inspect.live && key == "Enter" {
			ch.focusChat(true)
			return false
		}
		ch.signatureKey(key)
		return false
	}
	if ch.diff != nil {
		ch.diffKey(key)
		return false
	}
	if ch.direct != nil && ch.pendingTurn() && (key == "/" || key == "?") {
		if key == "?" {
			return c.harnessCommand("help", false)
		}
		ch.openCommands()
		return false
	}
	if ch.run != nil {
		if ch.direct != nil && (key == "i" || key == "a" || key == "Enter") {
			ch.editing = true
		}
		if key == "x" {
			if ch.direct != nil {
				ch.direct.stopping = true
			}
			ch.run.cancel()
			ch.run.status = "Cancelling"
		}
		return false
	}

	if ch.direct != nil {
		if len(ch.direct.batch.parts) > 0 && key == "q" {
			c.notice = "Message pending · Ctrl-C returns it to the draft"
			return false
		}
		switch key {
		case "q":
			return true
		case "/":
			ch.openCommands()
		case "i", "a", "Enter":
			ch.editing = true
		case "?":
			return c.harnessCommand("help", false)
		}
		return false
	}
	switch key {
	case "R":
		if c.integrated {
			c.notice = "Reload in manager center to keep your partner session open"
			break
		}
		data, err := c.handoff()
		if err != nil {
			c.notice = "Reload unavailable · " + err.Error()
			break
		}
		c.reload = data
		return true
	case "m":
		c.openModels("", false)
	case "/":
		ch.openCommands()
	case "i", "a", "Enter":
		ch.editing = true
		ch.scroll = 1 << 20
	case "s":
		if ch.peer != "" {
			ch.split = !ch.split
			ch.editing = true
		}
	case "d":
		if ch.key.work {
			ch.loadDiff()
		}
	case "N":
		ch.reset = true
	case "h", "Esc":
		ch.split = false
		c.chat = nil
		c.refresh()
	case "q":
		return true
	}
	return false
}

func (c *center) drawChat(s tcell.Screen, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	ch := c.chat
	w, _ := s.Size()
	if tw := c.workWidth(w); tw > 0 {
		ch.direct.outline.draw(s, tw, h, accent)
	}
	p, ok := c.panel(w)
	if ch.direct != nil {
		ch.direct.panelOpen = ok
		ch.direct.railVisible = ok && p.left > workspaceInset+c.workWidth(w)
		if !ok && ch.inspect != nil && ch.inspect.live {
			ch.editing = false
		}
	}
	if !ok && c.workWidth(w) > 0 && ch.direct.outline.focus {
		ch.direct.outline.details(put, accent, width, h)
		return
	}
	if ok {
		c.drawPanel(s, p, accent, warning, h)
		return
	}
	if ch.managerView() != nil {
		c.drawManager(s, put, accent, warning, x, width, h)
		return
	}
	if ch.menu != nil && ch.menu.tasks != nil {
		c.drawTasks(s, put, accent, warning, x, width, h)
		return
	}
	if ch.inspect != nil {
		c.drawSignature(s, ch.inspect, put, accent, warning, x, width, h)
		return
	}
	if ch.diff != nil {
		c.drawDiff(put, accent, warning, width, h)
		return
	}
	if ch.menu != nil {
		c.pageSize = h - 6
		if ch.menu.models != nil {
			ch.drawModels(put, accent, width, h)
		} else {
			c.drawCommands(put, accent, x, width, h)
		}
		return
	}
	c.drawConversation(s, put, accent, warning, x, width, h)
}

func (c *center) drawConversation(s tcell.Screen, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	ch := c.chat
	normal := tcell.StyleDefault
	muted := normal.Dim(true)
	title := ch.key.actor + " · " + ch.team.Name
	if ch.link != nil {
		title += " / " + ch.key.address.Project + " · " + string(ch.key.address.WorkspaceID)[:6] + "…"
	}
	prefix := "◆  MANAGER   /   "
	if ch.key.work {
		prefix = "◆  WORK   /   "
		title = ch.key.actor + " · " + ch.key.address.Project
	}
	if ch.model.Model != "" {
		label := modelLabel(ch.model.Model)
		if width < 54 {
			prefix = "◆  "
			if ch.key.work {
				prefix = "◆ WORK  "
			}
			title = ch.key.actor
		}
		title += " · " + label
	}
	if ch.adapt {
		prefix = "◆ AUTO  "
	}
	if ch.direct != nil {
		if width < 54 {
			prefix = "◆  "
		}
		if link := ch.direct.link; link != nil {
			prefix = "◆ " + link.actor + " · "
		} else if team := ch.direct.team; team != nil {
			prefix = "◆ Team: " + team.Display() + " · "
		}
		if ch.run != nil {
			put(h-1, normal, ch.phaseLine(time.Now(), width))
		} else if ch.direct.releaseNotice != "" && time.Now().Before(ch.direct.noticeUntil) && ch.draft.GetTextLength() == 0 {
			put(h-1, normal, ch.direct.releaseNotice)
		} else {
			put(h-1, muted, ch.direct.footer(width))
		}
	}
	if ch.direct != nil && ch.direct.outline.visible() && ch.direct.session.TaskLabel == "" {
		prefix = "◆ Direct · no task · "
		if width < 54 {
			title = ch.key.actor + " · " + ch.direct.session.Mode
		}
	}
	if ch.direct != nil && ch.direct.session.TaskLabel != "" {
		prefix = "◆ /tasks · "
		label := ch.direct.session.TaskLabel
		if o := ch.direct.outline; o != nil {
			label = o.tree.Node(o.active).Label()
		}
		title = label + " · " + title
	}
	if d := ch.direct; d != nil && d.outline.visible() && uniseg.StringWidth(prefix+title) > width {
		// Long task/model labels must never hide the shell access mode.
		access := " · " + d.session.Mode
		title = runewidth.Truncate(strings.TrimSuffix(title, access), max(1, width-uniseg.StringWidth(prefix+access)), "…") + access
	}
	put(1, accent, prefix+title)
	footer := "i write  j/k scroll  h back  N new  q quit"

	if ch.key.work {
		footer = "i write  d diff  N new  h back"
		if ch.peer != "" {
			footer = "i write  d diff  s helper  h back"
		}
	}
	if width >= len(footer)+19 {
		footer += "  m model  R reload"
	} else {
		footer = "i write  m model  R reload  h back"
	}
	if ch.direct != nil {
		footer = "i write  j/k scroll  l panel  h hide"
	}
	bottom := h - 3
	switch {
	case ch.reset:
		footer = "Clear this chat?   y yes   Esc no"
	case ch.run != nil:
		footer = fmt.Sprintf("%s · %ds    x cancel", ch.run.status, int(time.Since(ch.started).Seconds()))
		if ch.direct != nil {
			footer = fmt.Sprintf("Ctrl-C stop · %ds · %s", int(time.Since(ch.started).Seconds()), ch.run.status)
			if ch.editing {
				lines := min(3, max(1, h-11))
				bottom -= lines
				put(bottom, accent, "›")
				ch.draft.SetRect(x+2, bottom, width-2, lines)
				ch.draft.Draw(s)
				bottom--
				footer = "Enter queue · " + footer
			}
		}
	case ch.editing:
		footer = "Enter send   / commands   Ctrl-J newline   Esc normal"
		if width < 54 {
			footer = "Enter send  / commands  Esc normal"
		}
		lines := min(3, max(1, h-11))
		bottom -= lines
		put(bottom, accent, "›")
		ch.draft.SetRect(x+2, bottom, width-2, lines)
		ch.draft.Draw(s)
		bottom--
	default:
		if ch.draft.GetTextLength() > 0 && ch.direct == nil {
			put(bottom, muted, "Unsent draft · i to edit")
			bottom--
		}
	}
	if d := ch.direct; d != nil {
		// Keep the scroll range stable when Esc moves focus out of the composer.
		if !ch.editing {
			bottom -= min(3, max(1, h-11))
			if ch.draft.GetTextLength() > 0 {
				put(bottom, muted, "Unsent draft · i to edit")
			}
			bottom--
		}
		// Reserve the upper composer rule in both modes so Esc never moves
		// the transcript. Compact windows keep the space for queued messages.
		if h >= 14 {
			bottom--
		}
		bottom = ch.drawQueue(s, accent, x, width, bottom)
	}
	if ch.skillHint != "" {
		put(bottom, accent, "Next · "+ch.skillHint)
		bottom--
	}
	if ch.split {
		put(bottom, warning, "Next: allow 1 helper · "+ch.peer)
		bottom--
	}
	if ch.mustChoose {
		put(bottom, warning, "Model unavailable · Esc m to pick")
		bottom--
	} else if c.notice != "" {
		put(bottom, warning, c.notice)
		bottom--
	} else if ch.signatureNotice != "" {
		put(bottom, accent, ch.signatureNotice)
		bottom--
	} else if ch.failure != "" {
		put(bottom, warning, "Turn failed · "+ch.failure)
		bottom--
	}
	c.pageSize = max(1, bottom-2)
	if ch.lines == nil || ch.width != width {
		anchor := ch.readingPosition()
		ch.layout(width, accent)
		ch.reading = anchor
		if anchor != nil {
			if row := anchor.find(ch.lines); row >= 0 {
				ch.scroll, anchor.row = row, row
			}
		}
	}
	if ch.reading != nil && (ch.scroll != ch.reading.row || ch.jumpTurn > 0 || ch.direct.follow) {
		ch.reading = nil
	}
	ch.bottom = max(0, len(ch.lines)-c.pageSize)
	if ch.direct != nil && ch.jumpTurn > 0 {
		for i, l := range ch.lines {
			if l.turn == ch.jumpTurn {
				ch.scroll = i
				ch.direct.follow = false
				break
			}
		}
		ch.jumpTurn = 0
	}
	if ch.direct != nil && ch.direct.follow {
		ch.scroll = ch.bottom
	}
	ch.scroll = min(ch.scroll, ch.bottom)
	ch.visibleMessage = ch.readingMessage(c.pageSize)
	// Pin a preview only when none of the latest message is in the viewport.
	if d := ch.direct; d != nil && ch.run != nil && (ch.scroll >= d.messageEnd || ch.scroll+c.pageSize <= d.messageStart) {
		put(2, normal, "You · "+strings.Join(strings.Fields(d.lastMessage), " "))
	}
	if ch.scroll+c.pageSize < len(ch.lines) && ch.editing && (ch.direct == nil || ch.direct.signIn == nil && len(ch.direct.batch.parts) == 0) {
		footer = "Scroll down · Esc then G for latest"
	}
	footerStyle := muted
	if ch.run != nil || ch.direct != nil && len(ch.direct.batch.parts) > 0 {
		footerStyle = normal
	}
	if ch.direct != nil && (ch.direct.outline == nil || !ch.direct.outline.focus) && !ch.reset && ch.menu == nil && ch.inspect == nil && ch.diff == nil && (ch.direct.dockView == nil || !ch.direct.dockView.focus) {
		// The gap below the draft stays put in both modes, even during a turn.
		badge, hint, action := " NORMAL ", "i  Write", "write"
		if ch.editing {
			badge, hint, action = writeBadge, writeHint, "Esc"
		}
		mode := modeStyle(s, ch.editing)
		line(s, x, h-3, width, mode, badge)
		pos := x + len(badge) + 2
		line(s, pos, h-3, width-len(badge)-2, normal.Underline(true), hint)
		c.control(pos, h-3, hint, action)
		if label := ch.direct.cache.badge(width - cacheBadgeGap); label != "" {
			style := normal
			if ch.direct.cache.warning() {
				style = warning.Bold(true)
			}
			line(s, x+width-len(label), h-3, len(label), style, label)
		}
	}
	c.partnerFooter(put, x, h-2, width, footerStyle, footer)
	for i, l := range ch.lines[ch.scroll:min(len(ch.lines), ch.scroll+c.pageSize)] {
		if l.runs == nil {
			put(3+i, l.style, l.text)
			continue
		}
		offset := 0
		for _, span := range l.runs {
			if offset >= width {
				break
			}
			line(s, x+offset, 3+i, width-offset, span.style, span.text)
			offset += uniseg.StringWidth(span.text)
		}
	}
}

// Use the chat viewport, not the side panel's page size. At the live edge
// prefer the newest visible message; otherwise use the center of the page.
// Headers and visual separators fall back to the nearest message.
func (ch *centerChat) readingMessage(height int) string {
	rows := ch.lines[ch.scroll:min(len(ch.lines), ch.scroll+height)]
	middle := len(rows) / 2
	if ch.scroll == ch.bottom {
		middle = len(rows) - 1
	}
	for distance := 0; distance < len(rows); distance++ {
		if i := middle + distance; i < len(rows) && rows[i].source != "" {
			return rows[i].source
		}
		if i := middle - distance; i >= 0 && rows[i].source != "" {
			return rows[i].source
		}
	}
	return ""
}

// Only reflow the transcript on resize or a turn boundary, never per keystroke.
func (ch *centerChat) layout(width int, accent tcell.Style) {
	normal := tcell.StyleDefault
	muted := normal.Dim(true)
	var lines []chatLine
	// Completed direct turns are immutable until a session switch. Keep
	// their wrapped Markdown, and only lay out the streaming tail per frame.
	start := 0
	if ch.direct != nil && ch.width == width && ch.historyCount <= len(ch.turns) {
		lines = ch.historyLines
		start = ch.historyCount
	}
	add := func(text string, style tcell.Style) {
		for _, l := range wrapCenter(strings.ReplaceAll(text, "\t", "  "), width) {
			lines = append(lines, chatLine{text: l, style: style})
		}
	}
	message := func(text string, reply bool) {
		first := len(lines)
		if reply {
			lines = append(lines, markdownReply(text, width, accent)...)
		} else {
			add(text, normal)
		}
		for i := first; i < len(lines); i++ {
			lines[i].source = text
		}
	}
	if len(ch.turns) == 0 && ch.run == nil {
		add("What are we working on?", normal.Bold(true))
		scope := "No board"
		if ch.link != nil {
			scope = "Shared board tools enabled"
		}
		if ch.key.work {
			scope = "Private Git copy"
		}
		if ch.direct != nil {
			scope = ch.direct.session.Mode
		}
		if ch.direct != nil && ch.direct.session.Connection == "Claude" {
			add(scope+" · Claude Code · Pro/Max", normal)
			add("To avoid extra charges, turn off usage credits in Claude Settings → Usage.", normal)
		} else {
			add(scope+" · Uses your account", muted)
		}
	}
	for i := start; i < len(ch.turns); i++ {
		first := len(lines)
		turn := ch.turns[i]
		if turn.boardEvent {
			add("Board", muted)
		} else {
			add("You", muted)
		}
		message(turn.Prompt, false)
		add("", normal)
		if ch.showReply && i == len(ch.turns)-1 {
			ch.scroll = len(lines)
			ch.showReply = false
		}
		author := ch.key.actor
		if turn.Model != "" {
			author += " · " + modelLabel(turn.Model)
		}
		if turn.Signature > 0 {
			author += fmt.Sprintf(" · r%d", turn.Signature)
		}
		add(author, accent)
		for _, u := range turn.updates {
			add(u, normal)
		}
		message(turn.Reply, true)
		for j := first; j < len(lines); j++ {
			lines[j].turn = i + 1
		}
		add("", normal)
	}
	if ch.direct != nil {
		ch.historyCount = len(ch.turns)
		ch.historyLines = lines
		if len(ch.turns) == 0 {
			ch.historyLines = nil
		}
	}
	if ch.run != nil {
		// A follow-up isn't a reply. Switch labels only when the speaker changes.
		if ch.run.boardEvent {
			add("Board", muted)
		} else {
			add("You", muted)
		}
		user := true
		speaker := func(nextUser bool) {
			if user == nextUser {
				return
			}
			user = nextUser
			add("", normal)
			if user {
				add("You", muted)
			} else {
				add(ch.key.actor, accent)
			}
		}
		userMessage := func(text string) {
			start := len(lines)
			message(text, false)
			if d := ch.direct; d != nil {
				d.lastMessage = text
				d.messageStart, d.messageEnd = start, len(lines)
			}
		}
		if ch.run.boardEvent {
			message(ch.run.prompt, false)
		} else {
			userMessage(ch.run.prompt)
		}
		if d := ch.direct; d != nil {
			for _, u := range d.progress {
				speaker(u.user)
				if u.user {
					userMessage(u.text)
				} else {
					add(u.text, normal)
				}
			}
			if d.text.Len() > 0 {
				speaker(false)
				message(d.text.String(), true)
			}
		}
	}
	ch.lines, ch.width = lines, width
}
