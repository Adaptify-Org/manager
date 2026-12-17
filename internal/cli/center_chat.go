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
	updates                       []string
	Prompt, Reply, Model, Process string
	Signature                     int
}

type chatLine struct {
	runs  []chatSpan
	text  string
	style tcell.Style
}

type centerChat struct {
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
	scroll          int
	run             *centerTask
	started         time.Time
	failure         string
	progress        chan string
	lines           []chatLine
	width, bottom   int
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
	ch.draft = tview.NewTextArea().SetMaxLength(chatLimit).SetTextStyle(tcell.StyleDefault).SetPlaceholder("Message " + ch.key.actor + "…").SetPlaceholderStyle(tcell.StyleDefault.Dim(true))
	ch.draft.SetBackgroundColor(tcell.ColorDefault)
	if ch.direct != nil {
		ch.draft.SetChangedFunc(ch.direct.batch.delay)
	}
	ch.draft.Focus(nil)
}

// A bracketed paste is one edit, even when it contains newlines or normal-mode commands.
func (c *center) chatInput(ev tcell.Event) bool {
	ch := c.chat
	if p, ok := ev.(*tcell.EventPaste); ok {
		c.pasting = p.Start()
		c.pendingG, c.count = false, 0
		if !c.pasting && ch.direct != nil && ch.menu != nil {
			// Pasting an ID can filter the menu but never confirm a change.
			query := ch.menu.query + string(c.paste)
			if !c.invalidPaste && !strings.ContainsAny(query, "\r\n\t") && len(query) <= 518 &&
				(ch.menu.providerIDs != nil || ch.direct.sessions == nil && strings.HasPrefix(query, "model ")) {
				ch.menu.query, ch.menu.index = query, 0
			}
		} else if !c.pasting && ch.editing {
			text := string(c.paste)
			if !c.invalidPaste && ch.direct != nil && ch.run == nil && len(ch.direct.batch.parts) == 0 && ch.draft.GetTextLength() == 0 &&
				strings.HasPrefix(text, "/model ") && !strings.ContainsAny(text, "\r\n\t") && len(text) <= 519 {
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
	if k.Key() == tcell.KeyF3 && ch.direct != nil && ch.menu == nil {
		ch.toggleInspector()
		return true
	}
	if k.Key() == tcell.KeyCtrlC {
		if ch.direct != nil && (ch.menu != nil || ch.inspect != nil) && ch.pendingTurn() {
			ch.menu = nil
			ch.inspect = nil
			ch.editing = true
		}
		if d := ch.direct; d != nil && ch.run == nil && len(d.batch.parts) > 0 {
			text := d.batch.take()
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
			ch.inspect = nil
			return true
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
	if ch.inspect != nil {
		if ch.inspect.live && ch.direct.panelOpen && (key == "i" || key == "Enter") {
			ch.editing = true
			return false
		}
		if ch.inspect.update != nil && key == "y" {
			return ch.confirmUpdate()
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
	p, ok := c.panel(w)
	if ch.direct != nil {
		ch.direct.panelOpen = ok
		if !ok && ch.inspect != nil && ch.inspect.live {
			ch.editing = false
		}
	}
	if ok {
		c.drawPanel(s, p, accent, warning, h)
		return
	}
	if ch.inspect != nil {
		c.drawSignature(ch.inspect, put, accent, warning, width, h)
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
			ch.drawCommands(put, accent, h)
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
		if team := ch.direct.team; team != nil {
			prefix = "◆ Team: " + team.Display() + " · "
		}
		put(h-1, muted, ch.direct.footer(width))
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
		footer = "i write  j/k scroll  / commands  q quit"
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
		if ch.draft.GetTextLength() > 0 && (ch.direct == nil || !ch.direct.panelOpen) {
			put(bottom, muted, "Unsent draft · i to edit")
			bottom--
		}
	}
	if d := ch.direct; d != nil {
		// Reserve the same input rows when keyboard focus moves to the dock.
		if d.panelOpen && !ch.editing {
			bottom -= min(3, max(1, h-11))
			if ch.draft.GetTextLength() > 0 {
				put(bottom, muted, "Unsent draft · i to edit")
			}
			bottom--
		}
		queued, n := d.queuePreview(min(3, max(1, bottom-6)))
		for i, msg := range queued {
			put(bottom-len(queued)+1+i, normal, "Queued · "+strings.Join(strings.Fields(msg), " "))
		}
		bottom -= len(queued)
		if len(d.batch.parts) > 0 {
			footer = fmt.Sprintf("%d queued · 2s pause · ↑ recall", n)
			if ch.editing && ch.draft.GetTextLength() == 0 {
				footer += " · Enter now"
			}
			if ch.run != nil {
				footer += " · Ctrl-C stop"
			}
		} else if n > 0 {
			footer = fmt.Sprintf("%d queued · ↑ recall · ", n) + strings.TrimPrefix(footer, "Enter queue · ")
		}
	}
	if ch.direct != nil && !ch.editing && (ch.inspect != nil || ch.menu != nil) {
		footer = "Esc back to chat"
		if ch.inspect != nil && ch.inspect.live {
			footer = "i write · Esc back to chat"
		}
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
		ch.layout(width, accent)
	}
	ch.bottom = max(0, len(ch.lines)-c.pageSize)
	if ch.direct != nil && ch.direct.follow {
		ch.scroll = ch.bottom
	}
	ch.scroll = min(ch.scroll, ch.bottom)
	// Pin a preview only when none of the latest message is in the viewport.
	if d := ch.direct; d != nil && ch.run != nil && (ch.scroll >= d.messageEnd || ch.scroll+c.pageSize <= d.messageStart) {
		put(2, normal, "You · "+strings.Join(strings.Fields(d.lastMessage), " "))
	}
	if ch.scroll+c.pageSize < len(ch.lines) && ch.editing && (ch.direct == nil || len(ch.direct.batch.parts) == 0) {
		footer = "Scroll down · Esc then G for latest"
	}
	footerStyle := muted
	if ch.run != nil || ch.direct != nil && len(ch.direct.batch.parts) > 0 {
		footerStyle = normal
	}
	put(h-2, footerStyle, footer)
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
		add(scope+" · Uses your account", muted)
	}
	for i := start; i < len(ch.turns); i++ {
		turn := ch.turns[i]
		add("You", muted)
		add(turn.Prompt, normal)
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
		lines = append(lines, markdownReply(turn.Reply, width, accent)...)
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
		userMessage := func(text string) {
			add("You", muted)
			start := len(lines)
			add(text, normal)
			if d := ch.direct; d != nil {
				d.lastMessage = text
				d.messageStart, d.messageEnd = start, len(lines)
				add("", normal)
				add(ch.key.actor, accent)
			}
		}
		userMessage(ch.run.prompt)
		if ch.direct != nil {
			for _, u := range ch.direct.progress {
				if u.user {
					userMessage(u.text)
				} else {
					add(u.text, normal)
				}
			}
			if ch.direct.text.Len() > 0 {
				lines = append(lines, markdownReply(ch.direct.text.String(), width, accent)...)
			}
		}
	}
	ch.lines, ch.width = lines, width
}
