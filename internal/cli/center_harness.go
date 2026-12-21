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
	"manager/runtime"
)

// The same chat surface as an Actor. The foreground worker exclusively owns
// the direct session until its final event. Only the UI goroutine paints.
type harnessView struct {
	outline                  *workOutline
	actorLease               *runtime.Harness
	personal                 *direct.PersonalManager
	previewHits              []dialogHit
	clarify                  *direct.Clarification
	deferred                 bool
	dockView                 *terminalDock
	releaseNotice            string
	noticeUntil              time.Time
	openTerminal, nativeCopy bool
	tasks                    *direct.TaskStore
	taskTab                  *taskMenu
	workDrafts               map[workDraft]string
	workStores               map[direct.WorkRef]*direct.PersonalManager
	signIn                   *direct.SignInPause
	localSessions            []direct.SessionPresence
	scanning                 chan sessionScan
	workspace                *boardEnvironment
	workStore                *direct.WorkStore
	links                    direct.WorkLog
	activeAttempt            int
	linksErr                 error
	recents                  []direct.RecentChat
	recentsErr               error
	hideChats, railVisible   bool
	presenceFailed           bool
	auto                     autoUpdater
	link                     *actorConnection
	question                 *actorQuestion
	teamView                 teamPanel
	lab                      labPanel
	usage                    usagePanel
	chatPercent              int
	panelOpen                bool
	dock                     *signatureView // passive live view when chat owns the keyboard
	activity                 partnerActivity
	cache                    cacheWatch
	agentDetails             bool // shared by the dock and focused Agent view
	stopping                 bool
	build                    partnerBuild
	board, directoryBoard    *center
	restart                  *partnerRestart
	queuedUpdate             *partnerBuild // pinned target of the final /update in commands
	batch                    messageBatch
	commands                 []string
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

func harnessScreen(ctx context.Context, session *direct.Chat, dock *terminalDock, attach func(*harnessView) error) error {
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
	defer partner.chat.disconnectActor()
	d.board = board
	if path, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			d.build, _ = readPartnerBuild(resolved)
		}
	}
	if r, err := readReleases(d.build); err == nil && len(r.Builds) > 1 {
		if info, err := os.Stat(d.build.path); err == nil && time.Since(info.ModTime()) < 2*time.Minute {
			d.releaseNotice = "Manager " + d.build.id() + " · updated"
			d.noticeUntil = time.Now().Add(15 * time.Second)
		}
	}
	if err := attach(d); err != nil {
		return err
	}
	// A task already has an explicit workspace and its own navigation.
	// Original folder chats keep the existing Board and saved layout.
	if d.outline == nil || session.OriginalFolder() {
		if d.actorLease == nil && !session.Owned() && session.ID != "ephemeral" && session.Mode != "Private Git copy" {
			d.workspace = &boardEnvironment{root: currentBoardRoot()}
			d.workStore = session.WorkStore()
		}
		d.loadDirectoryBoard()
		layout := session.PanelLayout()
		if d.directoryBoard != nil && d.directoryBoard.client != nil && session.NewChat() {
			layout = direct.PanelLayout{Tasks: true}
		}
		d.restorePanel(layout)
	}
	d.attachTaskTree()
	app := terminalApp{dashboard: board, partner: partner, active: partner, dock: *dock}
	if len(app.dock.tabs) > 0 {
		d.dockView = &app.dock
	}
	for {
		app.run(ctx, s)
		o := d.outline
		if o == nil || !o.visit || ctx.Err() != nil {
			break
		}
		// Keep this session, its shell binding and the dashboard intact.
		// Only the launcher's foreground child can enter a task workspace.
		o.visit, o.focus = false, false
		if err := s.Suspend(); err != nil {
			return err
		}
		err := browseTasks(o.store, o.target, o.fresh, "")
		if resumeErr := s.Resume(); resumeErr != nil {
			return resumeErr
		}
		o.target, o.pending, o.again = "", nil, false
		o.scan()
		if err != nil {
			partner.notice = "Cannot open task tree · check manager tasks"
		}
	}
	*dock = app.dock
	if d.restart != nil {
		return d.restart
	}
	_ = session.SavePanel(d.panelLayout())
	if d.outline != nil && d.outline.bound != nil {
		return d.outline.bound
	}
	return nil
}

func newHarnessCenter(ctx context.Context, session *direct.Chat) *center {
	d := &harnessView{personal: session.PersonalManager(), tasks: session.TaskStore(), session: session, ctx: ctx, events: make(chan harnessEvent, 64), meter: session.Meter(), follow: true}
	d.resetCache()
	ch := &centerChat{direct: d, key: chatKey{actor: session.Model}, editing: true, scroll: 1 << 20}
	ch.team.Name = session.Mode
	if session.Connection != "" {
		ch.team.Name = session.Connection + " · " + session.Mode
	}
	if name := session.ActorName(); name != "" {
		ch.key.actor = name
		ch.team.Name = "Actor · " + session.Model + " · " + ch.team.Name
	}
	for _, x := range session.History() {
		ch.turns = append(ch.turns, chatTurn{boardEvent: x.BoardEvent, Prompt: x.Prompt, Reply: x.Answer, updates: publicUpdates(x.Results)})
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
	ch.startHarness(prompt, nil)
}

func (ch *centerChat) startHarness(prompt string, turn *runtime.BoardTurn) {
	d := ch.direct
	if d.dockView != nil {
		d.dockView.bind(d.session)
	}
	ctx, cancel := context.WithCancel(d.ctx)
	ch.run = &centerTask{boardEvent: turn != nil, prompt: prompt, status: "Preparing request", cancel: cancel}
	ch.started = time.Now()
	d.activity = partnerActivity{prior: d.session.Inspection(), phaseAt: ch.started}
	if d.dock != nil {
		d.dock.scroll = 0
	}
	if v := ch.inspect; v != nil && v.live {
		v.scroll = 0
	}
	ch.editing = ch.menu == nil && (ch.inspect == nil || ch.inspect.live && ch.editing)
	ch.newDraft()
	ch.failure = ""
	ch.scroll = 1 << 20
	ch.lines = nil
	d.follow = true
	d.text.Reset()
	d.progress = nil
	go func() {
		report := func(u direct.Update) {
			// Accepted input has left the queue. Like the done event, it must
			// reach the UI even if Ctrl-C races with delivery, for draft recovery.
			if u.FollowUp != "" {
				d.events <- harnessEvent{Update: u}
				return
			}
			select {
			case d.events <- harnessEvent{Update: u}:
			case <-ctx.Done():
			}
		}
		var answer string
		var err error
		if turn == nil {
			answer, err = d.session.Submit(ctx, prompt, report)
		} else {
			answer, err = d.actorLease.RunBoardTurn(ctx, turn, func(ctx context.Context) (string, error) {
				return d.session.SubmitBoard(ctx, turn.Label(), turn.Kind == "answer", turn.Shell, report)
			})
		}
		d.events <- harnessEvent{done: true, answer: answer, err: err}
	}()
}

func (ch *centerChat) updateHarness(ev harnessEvent) {
	d := ch.direct
	now := time.Now()
	d.activity.budget.observe(ev.Update)
	if ch.run == nil || !ch.run.boardEvent {
		d.observeCache(ev.Update)
	}
	if ev.RequestStart {
		d.activity.requests++
		d.activity.phaseAt = now
		if !d.stopping {
			ch.run.status = "Awaiting reply"
			if d.activity.budget.summarizing {
				ch.run.status = "Compacting context"
			}
		}
	}
	if ev.Clarify != nil || ev.SignIn != nil || ev.FollowUp != "" || ev.ToolDone || ev.Call != nil || ev.Text != "" && ch.run.status != "Writing" {
		d.activity.phaseAt = now
	}
	if ev.Clarify != nil && !d.stopping {
		d.clarify = ev.Clarify
		d.previewHits = nil
		d.deferred = false
		ch.run.status = "Waiting for your answer"
	}
	if ev.SignIn != nil && !d.stopping {
		d.signIn = ev.SignIn
		ch.run.status = "Sign-in paused · /login or /retry"
	}
	if ev.Usage != nil {
		d.meter = *ev.Usage
	}
	if ev.Text != "" {
		d.text.WriteString(ev.Text)
		ch.run.status = "Writing"
	}
	if ev.Activity != "" {
		if !d.stopping && d.activity.active == nil {
			ch.run.status = ev.Activity
			d.activity.phaseAt = now
		}
		d.progress = append(d.progress, harnessProgress{text: ev.Activity})
	}
	if ev.FollowUp != "" {
		d.activity.delivered++
		d.text.Reset()
		if !d.stopping {
			ch.run.status = "Preparing follow-up"
		}
		d.progress = append(d.progress, harnessProgress{text: ev.FollowUp, user: true})
	}
	if ch.run != nil && ch.run.attempt != nil {
		ch.run.attempt.observe(ev.Update, now)
	}
	if ev.ToolDone {
		d.activity.finish(now, ev.Update)
		if !d.stopping {
			ch.run.status = "Preparing tool results"
		}
	}
	if call := ev.Call; call != nil {
		d.activity.record(now, call)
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
		d.clarify = nil
		if v := ch.inspect; v != nil && (v.signIn != nil || v.clarify != nil) {
			ch.inspect = nil
			ch.editing = v.wasEditing
			ch.restoreReview(v)
		}
		d.signIn = nil
		d.activity.elapsed = now.Sub(ch.started)
		d.activity.finish(now, direct.Update{})
		d.activity.prior = direct.Inspection{}
		ch.run.cancel()
		if ev.answer != "" {
			history := d.session.History()
			x := history[len(history)-1]
			ch.turns = append(ch.turns, chatTurn{boardEvent: x.BoardEvent, Prompt: x.Prompt, Reply: ev.answer, updates: publicUpdates(x.Results)})
		}
		// A completed response can already be in the event queue when Ctrl-C
		// is pressed. Keep the answer, but never start another turn on cancel.
		if ev.err == nil && d.stopping {
			ev.err = context.Canceled
		}
		if ch.run.attempt != nil {
			ch.finishAttempt(ev)
		}
		d.stopping = false
		if ev.err != nil {
			ch.failure = ev.err.Error()
			// Do not run changes against a failed or interrupted turn.
			dropped := len(d.commands)
			d.clearCommands()
			var unsent []string
			if ev.answer == "" {
				if !ch.run.boardEvent {
					unsent = append(unsent, ch.run.prompt)
				}
				// Steering accepted by the worker is no longer in the pending queue.
				// A failed transaction did not commit those messages either.
				for _, u := range d.progress {
					if u.user {
						unsent = append(unsent, u.text)
					}
				}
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
			if dropped > 0 {
				ch.failure += fmt.Sprintf(" · cancelled %d queued command(s)", dropped)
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
	{"inspect", "Live partner activity", ""},
	{"board", "Work, team and ideas", ""},
	{"chats", "Navigate conversations and linked tasks", ""},
	{"lab", "Latest local experiment results", ""},
	{"split", "Chat width · /split 40 or /split auto", ""},
	{"save", "Review last reply as a private idea", ""},
	{"manager", "Personal Manager", ""},
	{"terminal", "Local terminal · Ctrl-] focus", ""},
	{"clear", "Fresh chat · confirm", ""},
	{"effort", "Reasoning level", ""},
	{"context", "Inspect working history and usage", ""},
	{"context budget", "Input estimates, history and repeated results", ""},
	{"context full", "Inspect original messages and tools", ""},
	{"context restore", "Restore all exchanges for replay", ""},
	{"desk", "Inspect the agent’s working note", ""},
	{"usage", "Reported session token totals", ""},
	{"usage all", "Account plans & saved chat tokens", ""},
	{"versions", "Local builds · i install · u undo", ""},
	{"install", "Review latest verified build", ""},
	{"rollback", "Review previous installed build", ""},
	{"update", "Restart into installed build · same chat and access", ""},
	{"sessions", "Open a saved conversation", ""},
	{"fork", "Continue in a separate session", ""},
	{"trace", "Inspect the last recorded model request", ""},
	{"model", "Choose connection and model", ""},
	{"login", "Sign-in help for this connection", ""},
	{"help", "Keyboard shortcuts and session info", ""},
	{"hide", "Hide the side panel", ""},
	{"select", "Native text selection · Esc resumes", ""},
	{"quit", "Close this session", "q"},
}

func (c *center) harnessCommand(name string, editing bool) bool {
	ch := c.chat
	d := ch.direct
	ch.editing = editing
	if name == "hide" {
		if d.outline.visible() {
			d.outline.hidden = true
		}
		d.dock = nil
		return false
	}
	if name == "select" {
		d.nativeCopy = true
		return false
	}
	if name == "terminal" {
		d.openTerminal = true
		return false
	}
	if name == "split" || strings.HasPrefix(name, "split ") {
		c.setPanelSplit(strings.TrimSpace(strings.TrimPrefix(name, "split")))
		return false
	}
	if name == "manager" {
		c.openManager(editing, "")
		return false
	}
	if name == "save" {
		c.saveIdea(false)
		return false
	}
	if name == "chats" {
		c.openChats("")
		return false
	}
	if name == "goldfish" {
		if ch.clearBlocker() != "" {
			c.notice = "Finish the current turn before reviewing"
			return false
		}
		g, err := d.session.Goldfish()
		if err != nil {
			c.notice = err.Error()
			return false
		}
		v := &managerView{actor: g.Reviewer, goldfish: g, draft: managerDraft("Ask for a fresh review…")}
		ch.menu = &chatMenu{manager: v, wasEditing: editing}
		ch.editing = false
		return false
	}
	if name == "tasks" && d.outline != nil {
		return c.openTaskTree()
	}
	if name == "tasks" || name == "board" {
		c.openTasks()
		return false
	}
	if name == "unqueue" {
		c.unqueueCommand()
		return false
	}
	if ch.pendingTurn() && !duringTurn(name) {
		c.enqueueCommand(name)
		return false
	}
	if name == "answer" {
		ch.reviewClarification()
		return false
	}
	if name == "login" || name == "retry" {
		if name == "retry" && (d.signIn == nil || d.stopping) {
			c.notice = "No paused request"
			return false
		}
		ch.reviewSignIn(editing)
		return false
	}
	if name == "reply" {
		ch.reviewQuestion(editing)
		return false
	}
	if name == "connect" || strings.HasPrefix(name, "connect ") {
		c.connectCommand(strings.TrimSpace(strings.TrimPrefix(name, "connect")), editing)
		return false
	}
	if name == "usage all" {
		c.selectPanel(usageTab)
		return false
	}
	if name == "lab" {
		c.selectPanel(labTab)
		return false
	}
	if name == "inspect" {
		d.lab.visible = false
		d.usage.visible = false
		d.taskTab = nil
		d.teamView.visible = false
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
	if name == "versions" || name == "install" || name == "rollback" {
		c.reviewVersions(name, editing)
		return false
	}
	if name == "update" {
		if err := ch.checkUpdate(); err != nil {
			c.notice = err.Error()
			return false
		}
		return d.restart != nil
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
			d.selectTeam(nil)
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
	if name == "clear" {
		c.reviewClear(editing)
		return false
	}
	if name == "effort" || strings.HasPrefix(name, "effort ") {
		c.effortCommand(name, editing)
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
		if err := ch.switchHarness(strings.TrimPrefix(name, "resume "), name == "fork"); err != nil {
			c.notice = err.Error()
			return false
		}
		c.notice = "Session " + d.session.ID
		return false
	}
	if name == "desk" {
		d.title = "Working desk"
		if ch.run != nil {
			text, _ := d.activity.prior.Read("/desk")
			d.inspection = "Before this turn · staged edits not shown.\n\n" + text
		} else {
			d.inspection, _ = d.session.Inspect("/desk")
		}
	} else if name == "context budget" {
		d.title = "Context budget"
		d.inspection = d.budgetReport()
	} else if name == "trace" {
		text, err := d.session.Trace()
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.inspection = text
		d.title = "Trace"
	} else if name == "models" || name == "model" {
		ch.menu = &chatMenu{wasEditing: editing}
		ch.menu.sources = d.session.Sources()
		ch.editing = false
		ch.loadCatalog(0)
		return false
	} else if id, ok := strings.CutPrefix(name, "model "); ok {
		return c.reviewModel(direct.ModelSource{}, id, editing)
	} else if name == "undo" {
		text, err := d.session.Undo(false)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.inspection = text
		d.undo = true
	} else if name == "help" {
		d.inspection = fmt.Sprintf("Session %s · %s · %s\n\n/login shows sign-in help · /retry reviews a paused request\nBusy: /model and other changes queue locally · /unqueue removes the last\nEnter groups sentences after 2 seconds of quiet · empty Enter sends now\n↑ recalls the last queued text · Ctrl-J newline · Ctrl-C interrupt\nLive: @path Tab completes · @image:path attaches an image · /skill lists skills\n/terminal · Ctrl-] switches focus · local shell\n/split 40 sets chat width to 40%% · /split auto resets\n/manager · private continuity · Ctrl-R attach earlier requests · review before sending\nDrag text then Ctrl-S to save privately · /save last reply\n/board · save ideas, switch focus, share goals or hand off\n/inspect for Agent · /board for Board · /lab for results · /usage all for accounts · r checks plans · /hide hides the panel · Esc returns to chat\nTab command center · drag to copy · /select for native selection · Esc resumes\nEsc normal · i input in focused pane · Space then arrows or hjkl, Enter selects pane\nAgent: d toggles details · Board: i private idea · Terminal: i type · Center: i find\nAlt + arrows or hjkl moves focus directly · click pane or tab\nCtrl-U/D half page · q quit · // literal slash\n\n/context shows replay and shell results.\n/context budget shows estimated input composition and history.\n/desk shows the agent’s working note in live shell chats.\n/context full shows the original history.\n/context restore restores all exchanges, not file edits. /undo previews local text changes.\n\n/clear starts a fresh chat · /effort chooses reasoning level · /effort high\n/sessions opens local history · /fork branches the conversation\n/model · ← → connection · /model ID uses current connection\n/trace inspects the last recorded request\nUse -c to resume a saved session from this directory.", d.session.ID, d.session.Mode, d.session.Runtime)
		if d.build.path != "" {
			d.inspection = fmt.Sprintf("Manager %s · build %s\nClick a question or press Esc then Enter · /versions · /install · /rollback\n/update resumes the same chat when idle · /unqueue cancels a queued update.\n%s", version, d.build.id(), d.inspection)
			d.title = "Help"
			if d.auto.state != "" {
				d.inspection = "Auto-update · " + d.auto.state + "\n" + d.inspection
			}
		}
		if d.session.Owned() {
			d.inspection += "\nPinned Actor · Ctrl-b w switches Actors · Ctrl-b d detaches without stopping work. /quit releases the Actor. Relaunch with manager actor open and -c to resume."
		} else if d.session.CanInspectTeam() {
			d.inspection += "\n/team NAME allows read-only Actor status after confirmation. /team off disables new reads.\n/connect TEAM ACTOR attaches an MCP Actor · /reply reviews a question · /connect off leaves."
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
		d.inspection = "Excludes current work. /inspect shows live activity.\n\n" + text
	} else {
		text, err := d.session.Inspect("/" + name)
		if err != nil {
			c.notice = err.Error()
			return false
		}
		d.meter = d.session.Meter()
		if name == "context restore" {
			d.activity.budget = budgetView{}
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
	if d.session.Connection == "Claude" {
		return d.contextLine(width)
	}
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

// A model change continues the current chat, including drafts, scrollback,
// local commands and public activity. Drop model-specific grants and meters.
func (ch *centerChat) changedModel() {
	d := ch.direct
	ch.disconnectActor()
	if d.team != nil {
		d.selectTeam(nil)
	}
	d.usage = usagePanel{}
	d.activity.budget = budgetView{}
	d.activity.prior = direct.Inspection{}
	d.personal = d.session.PersonalManager()
	if d.session.ID != "ephemeral" {
		d.tasks = d.session.TaskStore()
		d.resetWorkStore()
	}
	d.meter = d.session.Meter()
	d.resetCache()
	ch.modelHeader()
	ch.signatureNotice = ""
}

func (ch *centerChat) modelHeader() {
	d := ch.direct
	ch.key.actor = d.session.Model
	ch.draft.SetPlaceholder("Message " + ch.key.actor + "…")
	ch.team.Name = d.session.Mode
	if d.session.Connection != "" {
		ch.team.Name = d.session.Connection + " · " + d.session.Mode
	}
}

func (ch *centerChat) switchHarness(id string, fork bool) error {
	d := ch.direct
	_ = d.session.SavePanel(d.panelLayout())
	if err := d.session.Switch(id, fork); err != nil {
		return err
	}
	ch.reloadHarness()
	if !fork {
		d.restorePanel(d.session.PanelLayout())
	}
	return nil
}

func (ch *centerChat) reloadHarness() {
	if o := ch.direct.outline; o != nil && ch.direct.session.OriginalFolder() {
		if _, id := ch.direct.session.TaskLocation(o.window.address()); id != "" && id != o.active {
			o.active = id
			o.leave()
			if t, err := o.store.Load(); err == nil {
				o.show(t, id)
				o.workers = o.store.Workers(t)
			}
			o.scan()
		}
	}
	ch.clip = ideaClip{}
	ch.pausedIdea = nil
	ch.jumpTurn = 0
	ch.disconnectActor()
	d := ch.direct
	d.selectTeam(nil)
	d.usage = usagePanel{}
	d.personal = d.session.PersonalManager()
	d.workStores, d.workDrafts = nil, nil
	if d.session.ID != "ephemeral" {
		d.tasks = d.session.TaskStore()
		d.resetWorkStore()
	}
	// A new conversation must not inherit requests intended for the old one.
	d.clearCommands()
	d.activity = partnerActivity{}
	ch.modelHeader()
	ch.signatureNotice = ""
	ch.turns = nil
	ch.historyLines, ch.historyCount = nil, 0
	d.follow = true
	ch.lines = nil
	ch.scroll = 1 << 20
	ch.failure = ""
	d.meter = d.session.Meter()
	d.resetCache()
	for _, x := range d.session.History() {
		ch.turns = append(ch.turns, chatTurn{boardEvent: x.BoardEvent, Prompt: x.Prompt, Reply: x.Answer, updates: publicUpdates(x.Results)})
	}
}
