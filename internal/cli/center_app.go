// One terminal and event loop. The personal session and managed Actors keep
// distinct histories, credentials, drafts and workers, even when off screen.
package cli

import (
	"context"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"manager/internal/direct"
)

type terminalApp struct {
	workspace                  workspaceFocus
	clickedExit                bool
	boardX                     int
	dock                       terminalDock
	terminalX                  int
	partner, dashboard, active *center
	loaded                     bool
	mouse                      pointerState
	navEnd, copyX, inspectX    int
	native, discardPaste       bool
	feedback                   string
	until                      time.Time
	frame                      terminalFrame
}

func (a *terminalApp) switchView() {
	if a.partner == nil {
		return
	}
	if a.active == a.partner {
		a.active = a.dashboard
		if !a.loaded {
			a.dashboard.refresh()
			a.dashboard.selectPreferredActor()
			a.loaded = true
		}
	} else {
		a.active = a.partner
	}
	a.feedback = ""
}

func (a *terminalApp) run(ctx context.Context, s tcell.Screen) {
	s.EnablePaste()
	s.EnableMouse(tcell.MouseMotionEvents)
	a.frame.Screen = s
	keys := make(chan tcell.Event)
	// This loop may return to the task launcher before the chat ends.
	done := make(chan struct{})
	defer func() {
		close(done)
		for range keys {
		} // join the sole event reader before returning to this screen
	}()
	go s.ChannelEvents(keys, done)
	board := a.dashboard
	defer func() {
		if board.task != nil {
			board.task.stopAndWait()
		}
	}()
	var updates <-chan harnessEvent
	if a.partner != nil {
		ch := a.partner.chat
		updates = ch.direct.events
		ch.direct.auto.quietSince = time.Now()
		defer ch.direct.batch.take()
		defer func() {
			if v := ch.managerView(); v != nil {
				v.stop()
			}
		}()
		defer func() {
			if ch.run != nil {
				ch.run.cancel()
				for ev := range updates {
					if ev.done {
						break
					}
				}
			}
		}()
	}
	refresh := time.NewTicker(3 * time.Second)
	defer refresh.Stop()
	// Batch bursts of input, resize, wheel and token events into one frame.
	// Keep an idle terminal idle, including when a hidden worker is streaming.
	var paint, command <-chan time.Time
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	a.draw()
	for {
		var outlines <-chan outlineSnapshot
		var personal <-chan direct.ManagerReply
		var result <-chan teamResult
		var lab, usage, plans <-chan string
		var catalog <-chan modelCatalog
		var sessions <-chan sessionScan
		var checkout <-chan checkoutView
		var snapshot <-chan boardResult
		var incoming <-chan *actorQuestion
		var finished <-chan string
		if a.partner != nil {
			if m := a.partner.chat.menu; m != nil {
				catalog = m.pending
				if m.manager != nil {
					personal = m.manager.pending
				}
			}
			d := a.partner.chat.direct
			if d.outline != nil {
				outlines = d.outline.pending
			}
			result = d.teamView.pending
			lab = d.lab.pending
			usage = d.usage.pending
			plans = d.usage.plans
			sessions = d.scanning
			if d.workspace != nil {
				checkout = d.workspace.pending
			}
			if d.taskTab != nil {
				snapshot = d.taskTab.live.pending
			}
			if d.link != nil {
				if d.question == nil {
					incoming = d.link.incoming
				} else {
					finished = d.question.finished
				}
			}
		}
		if a.workspace.picking || a.dock.focus || a.dock.review != nil || !a.commandReady() {
			command = nil
		} else if command == nil {
			command = time.After(commandPause)
		}
		var send <-chan time.Time
		if a.partner != nil && !a.partner.pasting && !a.partner.chat.direct.stopping {
			if timer := a.partner.chat.direct.batch.timer; timer != nil {
				send = timer.C
			}
		}
		select {
		case <-a.workspace.hover.ready:
			if !a.applyHover() {
				continue
			}
			// Show the new input owner before handling another keystroke.
			paint = nil
			a.draw()
			continue
		case req := <-a.dock.requests:
			a.receiveTerminalRequest(req)
		case <-a.dock.reviewDone():
			a.dock.review = nil
		case <-a.dock.changed:
			if remote := a.dock.remote; remote != nil {
				r := remote.call(tabRequest{Op: "status"})
				if r.Failed {
					return
				}
				a.dock.syncTabs(r)
			}
			if a.active != a.partner || a.dock.collapsed || a.dock.review != nil {
				continue
			}
		case <-command:
			command = nil
			a.runQueuedCommand()
			if a.partner.chat.direct.restart != nil {
				return
			}
		case value := <-snapshot:
			if m := a.partner.chat.direct.taskTab; m != nil && m.live.pending == snapshot {
				m.live.boardResult = value
				m.live.pending = nil
			}
		case v := <-checkout:
			d := a.partner.chat.direct
			d.workspace.pending = nil
			d.workspace.view = &v
			if d.workspace.again {
				d.refreshCheckout()
			}
		case found := <-sessions:
			d := a.partner.chat.direct
			d.localSessions, d.presenceFailed = found.rows, found.err != nil
			if found.store != nil && d.workStore == found.store {
				d.recents, d.recentsErr = found.recents, found.recentErr
				if found.linksErr != nil || found.links.Revision >= d.links.Revision {
					d.links, d.linksErr = found.links, found.linksErr
				}
			}
			d.scanning = nil
		case q := <-incoming:
			a.partner.chat.direct.question = q
		case result := <-finished:
			ch := a.partner.chat
			if v := ch.inspect; v != nil && v.question != nil && v.question == ch.direct.question {
				ch.editing = v.wasEditing
				ch.inspect = nil
				ch.restoreReview(v)
			}
			ch.direct.question = nil
			a.partner.notice = result
		case snapshot := <-outlines:
			a.partner.chat.direct.outline.accept(snapshot)
		case r := <-personal:
			a.partner.chat.managerView().finish(r)
		case r := <-catalog:
			a.partner.chat.menu.finishCatalog(r)
		case text := <-plans:
			u := &a.partner.chat.direct.usage
			u.plans = nil
			u.report = text
			u.checked = time.Now()
		case text := <-usage:
			d := a.partner.chat.direct
			d.usage.pending = nil
			d.usage.text = text
		case text := <-lab:
			d := a.partner.chat.direct
			d.lab.pending = nil
			d.lab.text = text
		case r := <-result:
			d := a.partner.chat.direct
			if d.team == r.team {
				d.teamView.text = r.text
				d.teamView.pending = nil
			}
		case <-send:
			a.partner.chat.flushMessages()
		case <-ctx.Done():
			return
		case <-paint:
			paint = nil
			if !a.active.pasting && !a.native {
				a.draw()
			}
			continue
		case now := <-clock.C:
			if a.tryBoardTurn(now) {
				break
			}
			if a.partner != nil && a.partner.chat.direct.releaseNotice != "" && time.Now().After(a.partner.chat.direct.noticeUntil) {
				a.partner.chat.direct.releaseNotice = ""
			} else if a.feedback != "" && time.Now().After(a.until) {
				a.feedback = ""
			} else if a.active.chat == nil || a.active.chat.run == nil && (a.active != a.partner || a.partner.chat.direct.taskTab == nil) {
				continue
			}
		case now := <-refresh.C:
			if a.partner != nil && a.active == a.partner {
				o := a.partner.chat.direct.outline
				if o != nil && o.pending == nil {
					o.scan()
				}
			}
			if a.autoUpdate(now) {
				return
			}
			if a.partner != nil && a.active == a.partner && (a.partner.chat.direct.panelOpen || a.partner.chat.menu != nil && a.partner.chat.menu.tasks != nil || a.partner.chat.inspect != nil && a.partner.chat.inspect.live) {
				a.partner.chat.direct.lab.refresh()
				a.partner.chat.direct.refreshUsage()
				a.partner.chat.direct.refreshTeam()
				if m := a.partner.chat.direct.taskTab; m != nil {
					m.refreshWorkspace(a.partner.chat.direct)
				}
				a.partner.chat.direct.scanSessions()
			}
			if a.native || a.active != board || board.chat != nil || board.editor != nil || board.confirm || board.task != nil || board.pasting || a.mouse.down {
				continue
			}
			board.refresh()
		case result := <-board.diffResult():
			board.chat.finishDiff(result)
		case tool := <-board.chatProgress():
			if board.chat.run.status != "Cancelling" {
				board.chat.run.status = tool
			}
		case response := <-board.chatResult():
			board.chat.finish(response)
		case response := <-board.result():
			board.task.finish(response)
		case ev := <-updates:
			a.partner.chat.direct.auto.quietSince = time.Now()
			a.partner.chat.updateHarness(ev)
			if ev.done || ev.ToolDone {
				a.partner.chat.direct.outline.scan()
			}
			if a.active != a.partner && !ev.done {
				continue
			}
		case event, ok := <-keys:
			if m, ok := event.(*tcell.EventMouse); ok && a.trackHover(m) {
				// Motion alone must not trigger repaint or delay queued work.
				continue
			}
			command = nil
			if a.partner != nil {
				a.partner.chat.direct.auto.quietSince = time.Now()
			}
			if !ok || a.input(event) {
				return
			}
			// Don't make normal-mode scrolling wait behind streamed output.
			if k, ok := event.(*tcell.EventKey); ok && !a.native && !a.active.pasting {
				ch := a.active.chat
				if ch != nil && !ch.editing && ch.menu == nil && scrollKey(k) {
					paint = nil
					a.draw()
					continue
				}
			}
		}
		if paint == nil && !a.active.pasting && !a.native {
			paint = time.After(16 * time.Millisecond)
		}
	}
}

func (a *terminalApp) startNativeCopy() {
	a.feedback = ""
	a.native = true
	a.mouse = pointerState{}
	a.frame.DisableMouse()
	a.draw()
}

func (a *terminalApp) input(event tcell.Event) bool {
	a.workspace.hover = paneHover{}
	// Function keys belong only to a foreground terminal program. Ignore
	// them before a review, picker or text editor can interpret them.
	if k, ok := event.(*tcell.EventKey); ok && k.Key() >= tcell.KeyF1 && k.Key() <= tcell.KeyF64 && (!a.dock.focus || a.dock.closing || a.dock.review != nil) {
		return false
	}
	if handled, quit := a.outlineInput(event); handled {
		return quit
	}
	if a.workspaceInput(event) {
		return false
	}
	c := a.active
	if (c.chat == nil || c.chat.dialog().title == "" || a.dock.review != nil || a.dock.focus) && a.terminalInput(event) {
		return false
	}
	if a.native || a.discardPaste {
		if paste, ok := event.(*tcell.EventPaste); ok {
			a.discardPaste = paste.Start()
			return false
		}
		if a.discardPaste {
			return false
		}
	}
	if c.pasting {
		return c.handle(event)
	}
	if _, ok := event.(*tcell.EventResize); ok {
		c.controls = nil
		if c.chat != nil && c.chat.inspect != nil {
			c.chat.inspect.hits = nil
		}
		a.mouse = pointerState{}
		if a.native {
			a.draw()
		}
		return false
	}
	k, key := event.(*tcell.EventKey)
	if w, h := a.frame.Size(); w < 38 || h < 11 {
		return key && (k.Key() == tcell.KeyCtrlC || k.Rune() == 'q' && c.editor == nil && c.chat == nil)
	}
	if a.native && (!key || k.Key() != tcell.KeyEscape && k.Key() != tcell.KeyCtrlC) {
		return false
	}
	if m, ok := event.(*tcell.EventMouse); ok {
		a.clickedExit = false
		a.pointer(m)
		return a.clickedExit
	}
	if key {
		c.controls = nil
		a.mouse = pointerState{}
		if a.native {
			a.native = false
			a.frame.EnableMouse(tcell.MouseMotionEvents)
			return false
		}
		if ch := c.chat; ch != nil && !ch.editing && ch.menu == nil && ch.inspect == nil && ch.diff == nil && !ch.reset && !ch.mustChoose && ch.dialog().title == "" && k.Key() == tcell.KeyRune && k.Rune() == 'c' && k.Modifiers() == 0 {
			c.pendingG, c.count = false, 0
			if ch.visibleMessage == "" {
				a.flash("No message in view")
			} else {
				a.copyText(ch.visibleMessage)
			}
			return false
		}
		if a.partner != nil {
			if (c.chat == nil || c.chat.dialog().title == "") && k.Key() == tcell.KeyTab && a.canTab() {
				a.switchView()
				return false
			}
		}
	}
	// Leaving the dashboard never discards the personal session.
	quit := c.handle(event)
	if c == a.partner && c.chat.direct.nativeCopy {
		c.chat.direct.nativeCopy = false
		a.startNativeCopy()
		return false
	}
	if c == a.partner && c.chat.direct.openTerminal {
		c.chat.direct.openTerminal = false
		a.openTerminal(false)
	}
	if quit && c == a.partner && c.chat.direct.restart == nil && len(a.dock.tabs) > 0 {
		c.notice = "Close terminal tabs with × before quitting"
		return false
	}
	if quit && c == a.dashboard && a.partner != nil {
		a.switchView()
		return false
	}
	return quit
}

// Tab still completes @paths, navigates pickers and cycles board tabs.
func (a *terminalApp) canTab() bool {
	c := a.active
	if c.editor != nil || c.confirm || c.help || c.task != nil || c.client != nil && c.chat == nil {
		return false
	}
	ch := c.chat
	if ch == nil {
		return true
	}
	if ch.menu != nil || ch.diff != nil || ch.inspect != nil || ch.reset {
		return false
	}
	if ch.direct != nil && ch.editing {
		text := ch.draft.GetText()
		_, start, end := ch.draft.GetSelection()
		if start == end && end == len(text) && strings.HasPrefix(text[strings.LastIndexAny(text, " \t\n")+1:], "@") {
			return false
		}
	}
	return true
}

func (a *terminalApp) draw() {
	f := &a.frame
	if !a.mouse.down || a.mouse.draft != nil || a.mouse.resize != noDivider {
		w, h := f.Screen.Size()
		top, visible := a.paneLayout(w, h)
		f.viewHeight = chatHeight(top, visible)
		a.terminalX = 0
		if top == 0 {
			f.Clear()
			f.HideCursor()
		} else {
			a.active.draw(f)
			if w >= 38 && top >= 11 {
				a.drawBar(w)
			}
		}
		a.drawTerminal(w, h, top, visible)
		a.drawPaneFocus(w, top)
	}
	f.flush(&a.mouse)
}

func (a *terminalApp) drawBar(w int) {
	x, width := a.active.contentBounds(w)
	style := tcell.StyleDefault
	label := "p Saved actor"
	if a.partner != nil {
		label = "Tab Center"
		if a.active == a.dashboard {
			label = "Tab Partner"
			if !a.canTab() {
				label = "Partner"
			}
			if a.partner.chat.run != nil && width >= 48 {
				label += " · working"
			}
		} else if !a.canTab() {
			label = "Center"
		}
	} else if !a.active.options.global || a.active.chat != nil || a.active.client != nil || a.active.task != nil || a.active.help || a.active.editor != nil || a.active.filter != "" || a.active.detail || a.active.issues {
		label = ""
	}
	a.copyX, a.inspectX, a.boardX, a.navEnd = -1, -1, -1, x
	if a.native {
		line(&a.frame, x, 0, width, style.Bold(true), "Native copy · Esc to resume")
		return
	}
	if a.feedback != "" {
		label = ""
	}
	right := x + width
	ch := a.active.chat
	if a.active.workWidth(w) > 0 && !a.workspace.picking && (ch.direct.outline.active != "" && !ch.direct.session.OriginalFolder() || ch.direct.outline.focus) {
		// Keep the task bar quiet. Board and settings remain available by slash command.
		a.navEnd = x
		a.boardX, a.terminalX, a.inspectX, a.copyX = -1, 0, -1, -1
		if a.feedback != "" {
			line(&a.frame, x, 0, width, style.Bold(true), a.feedback)
		} else if a.canCopy() && !a.dock.focus {
			a.copyX = right - 10
			line(&a.frame, a.copyX, 0, 10, style.Underline(true), "Copy reply")
		}
		if ch.direct.outline.focus {
			if a.feedback == "" {
				line(&a.frame, x, 0, width-13, style.Bold(true), "Tasks · ↑↓ move · ←→ fold · Esc chat")
			}
			a.frame.HideCursor()
		}
		return
	}
	modal := ch != nil && ch.dialog().title != ""
	if modal {
		label = ""
	}
	if width >= 38 && a.partner != nil && a.active == a.dashboard && a.partner.chat.pendingReview() != "" {
		label = "Partner · review"
	}
	if a.active == a.partner && a.partner.chat.direct.question != nil && !a.partner.chat.direct.question.answering && !modal && width >= 68 && ch.inspect == nil && ch.menu == nil {
		label += " · /reply"
	}
	if label != "" {
		line(&a.frame, x, 0, width, style.Bold(true).Underline(true), label)
		a.navEnd = x + uniseg.StringWidth(label)
	}
	pos := a.navEnd + 2
	focus := a.focusLabel()
	if a.workspace.picking {
		a.navEnd = x
		focus = "PANE · " + []string{"Chat", "Panel", "Terminal"}[a.workspace.candidate] + " · Enter"
		pos = x
		line(&a.frame, x, 0, width, style, strings.Repeat(" ", width))
		line(&a.frame, x, 0, width, style.Bold(true).Reverse(true), focus+" · arrows move · Esc cancel")
		a.frame.HideCursor()
		return
	}
	size := min(uniseg.StringWidth(focus)+2, right-pos)
	badge := style.Bold(true).Reverse(true)
	if inputLabel(focus) || strings.HasPrefix(focus, "NORMAL ·") {
		badge = modeStyle(&a.frame, inputLabel(focus))
	}
	line(&a.frame, pos, 0, size, badge, " "+focus+" ")
	pos += size + 2
	if a.feedback != "" {
		if pos < right {
			line(&a.frame, pos, 0, right-pos, style.Bold(true), a.feedback)
		}
		return
	}
	if modal {
		return
	}
	if a.canCopy() && right-pos >= 22 {
		a.copyX = right - 10
		right -= 12
		line(&a.frame, a.copyX, 0, 10, style.Underline(true), "Copy reply")
	}
	if a.active == a.partner {
		if right-pos >= 20 {
			a.terminalX = right - 8
			right -= 10
			line(&a.frame, a.terminalX, 0, 8, style.Underline(true), "Terminal")
		}
		if ch.menu == nil && (ch.inspect == nil || ch.inspect.live) && right-pos >= 6 {
			a.inspectX = pos
			text := "Inspect"
			if ch.direct.panelOpen {
				text = "Hide"
			} else if ch.inspect != nil {
				text = "Back"
			}
			if right-pos < 7 {
				text = "Panel"
			}
			line(&a.frame, pos, 0, 10, style.Underline(true), text)
			pos += 9
			if ch.inspect == nil && right-pos >= 5 {
				a.boardX = pos
				line(&a.frame, pos, 0, 8, style.Underline(true), "Board")
				pos += 7
			}
			if ch.inspect == nil && ch.direct.workStore != nil && right-pos >= 5 {
				line(&a.frame, pos, 0, 5, style.Underline(true), "Chats")
				a.active.control(pos, 0, "Chats", "chats")
				pos += 7
			}
			if ch.inspect == nil && right-pos >= 8 {
				line(&a.frame, pos, 0, 8, style.Underline(true), "Versions")
				a.active.control(pos, 0, "Versions", "versions")
				pos += 10
			}
			if ch.inspect == nil && ch.direct.personal != nil && right-pos >= 7 {
				line(&a.frame, pos, 0, 7, style.Underline(true), "Manager")
				a.active.control(pos, 0, "Manager", "personal")
				pos += 9
			}
		}
	}
	if right-pos >= 6 && (ch == nil || ch.menu == nil && ch.inspect == nil) && !a.dock.focus {
		line(&a.frame, pos, 0, 6, style.Underline(true), "Select")
		a.active.control(pos, 0, "Select", "nativeCopy")
	}
}

func (a *terminalApp) canCopy() bool {
	ch := a.active.chat
	return ch != nil && ch.run == nil && ch.inspect == nil && ch.diff == nil && ch.menu == nil && len(ch.turns) > 0
}

func scrollKey(k *tcell.EventKey) bool {
	switch k.Key() {
	case tcell.KeyDown, tcell.KeyUp, tcell.KeyLeft, tcell.KeyRight, tcell.KeyCtrlD, tcell.KeyCtrlU, tcell.KeyHome, tcell.KeyEnd:
		return true
	case tcell.KeyRune:
		return strings.ContainsRune("jkGg", k.Rune())
	}
	return false
}
