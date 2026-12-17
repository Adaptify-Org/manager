// One terminal and event loop. The personal session and managed Actors keep
// distinct histories, credentials, drafts and workers, even when off screen.
package cli

import (
	"context"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

type terminalApp struct {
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
	s.EnableMouse(tcell.MouseDragEvents)
	a.frame.Screen = s
	keys := make(chan tcell.Event)
	go s.ChannelEvents(keys, ctx.Done())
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
		defer ch.direct.batch.take()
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
	var paint <-chan time.Time
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	a.draw()
	for {
		var send <-chan time.Time
		if a.partner != nil && !a.partner.pasting && !a.partner.chat.direct.stopping {
			if timer := a.partner.chat.direct.batch.timer; timer != nil {
				send = timer.C
			}
		}
		select {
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
		case <-clock.C:
			if a.feedback != "" && time.Now().After(a.until) {
				a.feedback = ""
			} else if a.active.chat == nil || a.active.chat.run == nil {
				continue
			}
		case <-refresh.C:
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
			a.partner.chat.updateHarness(ev)
			if a.active != a.partner && !ev.done {
				continue
			}
		case event, ok := <-keys:
			if !ok || a.input(event) {
				return
			}
		}
		if paint == nil && !a.active.pasting && !a.native {
			paint = time.After(16 * time.Millisecond)
		}
	}
}

func (a *terminalApp) input(event tcell.Event) bool {
	c := a.active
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
	if a.native && (!key || k.Key() != tcell.KeyF2 && k.Key() != tcell.KeyEscape && k.Key() != tcell.KeyCtrlC) {
		return false
	}
	if m, ok := event.(*tcell.EventMouse); ok {
		a.pointer(m)
		return false
	}
	if key {
		a.mouse = pointerState{}
		if k.Key() == tcell.KeyF2 || a.native {
			a.feedback = ""
			a.native = !a.native
			if a.native {
				a.frame.DisableMouse()
				a.draw()
			} else {
				a.frame.EnableMouse(tcell.MouseDragEvents)
			}
			return false
		}
		if a.partner != nil {
			if k.Key() == tcell.KeyF1 || k.Key() == tcell.KeyTab && a.canTab() {
				a.switchView()
				return false
			}
		}
	}
	// Leaving the dashboard never discards the personal session.
	quit := c.handle(event)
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
	if !a.mouse.down || a.mouse.draft != nil {
		a.active.draw(f)
		w, h := f.Size()
		if w >= 38 && h >= 11 {
			a.drawBar(w)
		}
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
				label = "F1 Partner"
			}
			if a.partner.chat.run != nil {
				label += " · working"
			}
		} else if !a.canTab() {
			label = "F1 Center"
		}
	} else if !a.active.options.global || a.active.chat != nil || a.active.client != nil || a.active.task != nil || a.active.help || a.active.editor != nil || a.active.filter != "" || a.active.detail || a.active.issues {
		label = ""
	}
	if a.native {
		label = "Native copy · F2 or Esc to resume"
	}
	if a.feedback != "" {
		label = a.feedback
	}
	line(&a.frame, x, 0, width, style.Bold(true), label)
	a.navEnd = x + uniseg.StringWidth(label)
	a.copyX, a.inspectX = -1, -1
	if a.native || a.feedback != "" {
		return
	}
	if a.active == a.partner && a.partner.chat.menu == nil && (a.partner.chat.inspect == nil || a.partner.chat.inspect.live) {
		a.inspectX = a.navEnd + 2
		text := "F3 Inspect"
		if a.partner.chat.direct.panelOpen {
			text = "F3 Hide"
		} else if a.partner.chat.inspect != nil {
			text = "F3 Back"
		}
		line(&a.frame, a.inspectX, 0, 10, style.Underline(true), text)
	}
	if width >= 64 {
		line(&a.frame, x+width-39, 0, 27, style.Dim(true), "Drag to copy · F2 native")
	}
	if a.canCopy() {
		a.copyX = x + width - 10
		line(&a.frame, a.copyX, 0, 10, style.Underline(true), "Copy reply")
	}
}

func (a *terminalApp) canCopy() bool {
	ch := a.active.chat
	return ch != nil && ch.run == nil && ch.inspect == nil && ch.diff == nil && ch.menu == nil && len(ch.turns) > 0
}
