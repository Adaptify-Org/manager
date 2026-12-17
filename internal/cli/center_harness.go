// Satisfies: S2.7.6.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"manager/internal/direct"
	"manager/internal/harness"
)

// The same chat surface as an Actor. The foreground worker exclusively owns
// the direct session until its final event. Only the UI goroutine paints.
type harnessView struct {
	panelOpen                bool
	dock                     *signatureView // passive live view when chat owns the keyboard
	activity                 partnerActivity
	stopping                 bool
	build                    partnerBuild
	board                    *center
	restart                  *partnerRestart
	batch                    messageBatch
	team                     *partnerTeam
	session                  *direct.Chat
	ctx                      context.Context
	events                   chan harnessEvent
	meter                    harness.Tokens
	inspection               string
	sessions                 []direct.SessionInfo
	title                    string
	undo                     bool
	progress                 []harnessProgress
	lastMessage              string
	messageStart, messageEnd int
	text                     strings.Builder
	follow                   bool
}

type harnessProgress struct {
	text string
	user bool
}

type harnessEvent struct {
	direct.Update
	done   bool
	answer string
	err    error
}

func harnessScreen(ctx context.Context, session *direct.Chat) error {
	s, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err = s.Init(); err != nil {
		return err
	}
	defer s.Fini()
	parent, stop := interrupt()
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	unblock := context.AfterFunc(parent, cancel)
	defer unblock()
	o, _ := parse([]string{"center"})
	board := &center{options: o, integrated: true}
	defer board.closeChats()
	partner := newHarnessCenter(ctx, session)
	d := partner.chat.direct
	d.board = board
	if path, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			d.build, _ = readPartnerBuild(resolved)
		}
	}
	app := terminalApp{dashboard: board, partner: partner, active: partner}
	app.run(ctx, s)
	if d.restart != nil {
		return d.restart
	}
	return nil
}

func newHarnessCenter(ctx context.Context, session *direct.Chat) *center {
	d := &harnessView{session: session, ctx: ctx, events: make(chan harnessEvent, 64), meter: session.Meter(), follow: true}
	ch := &centerChat{direct: d, key: chatKey{actor: session.Model}, editing: true, scroll: 1 << 20}
	ch.team.Name = session.Mode
	if session.Connection != "" {
		ch.team.Name = session.Connection + " · " + session.Mode
	}
	for _, x := range session.History() {
		ch.turns = append(ch.turns, chatTurn{Prompt: x.Prompt, Reply: x.Answer, updates: publicUpdates(x.Results)})
	}
	ch.newDraft()
	return &center{chat: ch}
}

func publicUpdates(results []harness.Result) []string {
	var lines []string
	for _, r := range results {
		if s := strings.TrimSpace(r.Call.Progress); s != "" {
			lines = append(lines, s)
		}
	}
	return lines
}

func (ch *centerChat) sendHarness(prompt string) {
	d := ch.direct
	ctx, cancel := context.WithCancel(d.ctx)
	ch.run = &centerTask{prompt: prompt, status: "Waiting for model", cancel: cancel}
	ch.started = time.Now()
	d.activity = partnerActivity{prior: d.session.Inspection()}
	ch.editing = ch.menu == nil && (ch.inspect == nil || ch.inspect.live && ch.editing)
	ch.newDraft()
	ch.failure = ""
	ch.scroll = 1 << 20
	ch.lines = nil
	d.follow = true
	d.text.Reset()
	d.progress = nil
	go func() {
		answer, err := d.session.Submit(ctx, prompt, func(u direct.Update) {
			select {
			case d.events <- harnessEvent{Update: u}:
			case <-ctx.Done():
			}
		})
		d.events <- harnessEvent{done: true, answer: answer, err: err}
	}()
}

func (ch *centerChat) updateHarness(ev harnessEvent) {
	d := ch.direct
	if ev.Usage != nil {
		d.meter = *ev.Usage
	}
	if ev.Text != "" {
		d.text.WriteString(ev.Text)
		ch.run.status = "Writing"
	}
	if ev.Activity != "" {
		d.progress = append(d.progress, harnessProgress{text: ev.Activity})
	}
	if ev.FollowUp != "" {
		d.progress = append(d.progress, harnessProgress{text: ev.FollowUp, user: true})
	}
	if ev.ToolDone && !d.stopping {
		ch.run.status = "Waiting for model"
	}
	if call := ev.Call; call != nil {
		d.activity.record(call)
		d.text.Reset()
		if s := strings.TrimSpace(call.Progress); s != "" {
			d.progress = append(d.progress, harnessProgress{text: s})
		}
		ch.run.status = call.Description
		if ch.run.status == "" {
			ch.run.status = call.Name
		}
		if d.session.Verbose && call.Name == "shell" {
			d.progress = append(d.progress, harnessProgress{text: fmt.Sprintf("[shell] %q", call.Input)})
		}
	}
	if ev.done {
		d.activity.elapsed = time.Since(ch.started)
		d.activity.prior = direct.Inspection{}
		ch.run.cancel()
		if ev.answer != "" {
			history := d.session.History()
			x := history[len(history)-1]
			ch.turns = append(ch.turns, chatTurn{Prompt: x.Prompt, Reply: ev.answer, updates: publicUpdates(x.Results)})
		}
		// A completed response can already be in the event queue when Ctrl-C
		// is pressed. Keep the answer, but never start another turn on cancel.
		if ev.err == nil && d.stopping {
			ev.err = context.Canceled
		}
		d.stopping = false
		if ev.err != nil {
			ch.failure = ev.err.Error()
			var unsent []string
			if ev.answer == "" {
				unsent = append(unsent, ch.run.prompt)
			}
			for s := d.session.Next(); s != ""; s = d.session.Next() {
				unsent = append(unsent, s)
			}
			if batch := d.batch.take(); batch != "" {
				unsent = append(unsent, batch)
			}
			if draft := ch.draft.GetText(); draft != "" {
				unsent = append(unsent, draft)
			}
			ch.draft.SetText(strings.Join(unsent, "\n"), true)
			if errors.Is(ev.err, context.Canceled) {
				ch.failure = "Interrupted · edits may remain"
			}
		}
		d.meter = d.session.Meter()
		d.text.Reset()
		d.progress = nil
		d.lastMessage = ""
		ch.run = nil
		if ev.err == nil {
			if next := d.session.Next(); next != "" {
				draft := ch.draft
				ch.sendHarness(next)
				ch.draft = draft
			}
		}
	}
	if ev.done || ev.Text != "" || ev.Call != nil || ev.Activity != "" || ev.FollowUp != "" {
		ch.lines = nil
	}
}

var harnessCommands = []chatCommand{
	{"inspect", "Live partner activity · F3", ""},
	{"context", "Inspect working history and usage", ""},
	{"context full", "Inspect original messages and tools", ""},
	{"context restore", "Restore all exchanges for replay", ""},
	{"usage", "Reported session token totals", ""},
	{"update", "Check installed build and resume this chat", ""},
	{"sessions", "Open a saved conversation", ""},
	{"fork", "Continue in a separate session", ""},
	{"trace", "Inspect the last recorded model request", ""},
	{"model", "Choose a model or type /model ID", ""},
	{"models", "Browse provider model IDs", ""},
	{"help", "Keyboard shortcuts and session info", ""},
	{"quit", "Close this session", "q"},
}

func (c *center) harnessCommand(name string, editing bool) bool {
	ch := c.chat
	d := ch.direct
	ch.editing = editing
	if ch.pendingTurn() && !duringTurn(name) {
		c.notice = "Available after this turn"
		return false
	}
	if name == "inspect" {
		ch.openInspector()
		return false
	}
	if skill, ok := strings.CutPrefix(name, "skill "); ok {
		text, err := d.session.PrepareSkill(skill)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		ch.draft.SetText(text+ch.draft.GetText(), true)
		ch.editing = true
		return false
	}
	if name == "quit" {
		return true
	}
	d.undo = false
	d.title = ""
	if name == "update" {
		if err := ch.checkUpdate(editing); err != nil {
			c.notice = err.Error()
		}
		return false
	}
	if name == "team" || strings.HasPrefix(name, "team ") {
		target := strings.TrimSpace(strings.TrimPrefix(name, "team"))
		switch target {
		case "":
			c.notice = "Use /team NAME or /team off · Tab to see teams"
		case "off":
			if err := d.session.SetActorStatus(nil); err != nil {
				c.notice = err.Error()
				return false
			}
			d.team = nil
			c.notice = "Actor status off · past results remain in chat"
		default:
			team, err := selectPartnerTeam(target)
			if err != nil {
				c.notice = err.Error()
				return false
			}
			d.inspection = fmt.Sprintf("Allow %s to read Actor status for %s (%s)?\n\nThe provider can receive Actor names, dashboard states, busy and total slots, and permission counts. No task text or logs. Results remain in chat history.\n\nThis chat only. /team off stops future reads. Live Bash access is unchanged.", d.session.Model, team.Display(), team.ID)
			ch.inspect = &signatureView{page: "context", wasEditing: editing, team: team}
			ch.editing = false
		}
		return false
	}
	if name == "sessions" {
		rows, err := d.session.Sessions()
		if err != nil {
			c.notice = err.Error()
			return false
		}
		if len(rows) == 0 {
			c.notice = "No saved sessions here"
			return false
		}
		d.sessions = rows
		ch.menu = &chatMenu{wasEditing: editing}
		ch.editing = false
		return false
	}
	if name == "fork" || strings.HasPrefix(name, "resume ") {
		if err := d.session.Switch(strings.TrimPrefix(name, "resume "), name == "fork"); err != nil {
			c.notice = err.Error()
			return false
		}
		ch.reloadHarness()
		c.notice = "Session " + d.session.ID
		return false
	}
	if name == "trace" {
		text, err := d.session.Trace()
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.inspection = text
		d.title = "Trace"
	} else if name == "models" || name == "model" {
		list, err := d.session.Models(d.ctx)
		menu := &chatMenu{wasEditing: editing, providerIDs: list}
		if err != nil {
			menu.providerIDs = []string{}
			menu.catalogError = err.Error()
		}
		ch.menu = menu
		ch.editing = false
		return false
	} else if id, ok := strings.CutPrefix(name, "model "); ok {
		text, err := d.session.ModelChangePrompt(id)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.inspection = text
		ch.inspect = &signatureView{page: "context", wasEditing: editing, confirm: id}
		ch.editing = false
		return false
	} else if name == "undo" {
		text, err := d.session.Undo(false)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.inspection = text
		d.undo = true
	} else if name == "help" {
		d.inspection = fmt.Sprintf("Session %s · %s · %s\n\nEnter groups sentences after 2 seconds of quiet · empty Enter sends now\n↑ recalls the last queued text · Ctrl-J newline · Ctrl-C interrupt\nLive: @path Tab completes · @image:path attaches an image · /skill lists skills\nF3 toggles the panel · /inspect focuses live activity · Esc returns to chat\nTab command center · drag to copy · F2 toggles terminal selection\nEsc normal · i write · j/k scroll · gg top · G bottom\nCtrl-U/D half page · q quit · // literal slash\n\n/context shows replay and shell results.\n/context full shows the original history.\n/context restore restores all exchanges, not file edits. /undo previews local text changes.\n\n/sessions opens local history · /fork branches the conversation\n/model opens the picker · /model ID switches to a fresh chat\n/trace inspects the last recorded request\nUse -c to resume a saved session from this directory.", d.session.ID, d.session.Mode, d.session.Runtime)
		if d.build.path != "" {
			d.inspection = fmt.Sprintf("Manager %s · build %s\n%s\n/update checks the installed build and resumes this chat.", version, d.build.id(), d.inspection)
			d.title = "Help"
		}
		if d.session.CanInspectTeam() {
			d.inspection += "\n/team NAME allows read-only Actor status after confirmation. /team off disables new reads."
			if d.team != nil {
				d.inspection += "\nSelected: " + d.team.Display() + " · " + d.team.ID
			}
		}
	} else if ch.run != nil {
		text, err := d.activity.prior.Read("/" + name)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.title = "Completed turns · snapshot"
		d.inspection = "Excludes current work. F3 in chat shows live activity.\n\n" + text
	} else {
		text, err := d.session.Inspect("/" + name)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.meter = d.session.Meter()
		if name == "context restore" {
			c.notice = strings.TrimSpace(text)
			return false
		}
		d.inspection = text
	}
	ch.inspect = &signatureView{page: "context", wasEditing: editing, notice: ""}
	ch.editing = false
	return false
}

func (d *harnessView) footer(width int) string {
	t := d.meter
	if t.Input == 0 {
		return "Context · not measured yet"
	}
	text := t.String()
	if len(text) > width {
		text = strings.Replace(text, "Context (last input): ", "Context · ", 1)
	}
	if len(text) > width {
		text = strings.Replace(text, " / unknown tokens", " tokens", 1)
	}
	if len(text) > width {
		text, _, _ = strings.Cut(strings.TrimPrefix(text, "Context · "), " · ")
		text = "Context · " + text
	}
	return text
}

func (ch *centerChat) reloadHarness() {
	d := ch.direct
	d.team = nil
	d.activity = partnerActivity{}
	ch.key.actor = d.session.Model
	ch.signatureNotice = ""
	ch.turns = nil
	ch.historyLines, ch.historyCount = nil, 0
	d.follow = true
	ch.lines = nil
	ch.scroll = 1 << 20
	ch.failure = ""
	d.meter = d.session.Meter()
	for _, x := range d.session.History() {
		ch.turns = append(ch.turns, chatTurn{Prompt: x.Prompt, Reply: x.Answer, updates: publicUpdates(x.Results)})
	}
}
