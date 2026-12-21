// Satisfies: S2.7.6.
package cli

import (
	"fmt"
	"strings"
	"time"
)

// Only the UI owns this queue. Never put commands in direct.Chat's message
// queue: a worker may consume that queue in the middle of a tool loop.
const maxQueuedCommands = 32

func queueableCommand(name string) bool {
	switch name {
	case "model", "models", "sessions", "fork", "trace", "context restore", "undo", "team", "connect":
		return true
	}
	for _, prefix := range []string{"effort ", "model ", "team ", "connect ", "skill "} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func (c *center) enqueueCommand(name string) {
	d := c.chat.direct
	switch {
	case !queueableCommand(name) || d.stopping:
		c.notice = "Available after this turn"
	case d.queuedUpdate != nil:
		c.notice = "Update queued · /unqueue before adding commands"
	case len(d.commands) >= maxQueuedCommands:
		c.notice = "Command queue full · /unqueue removes the last command"
	default:
		d.commands = append(d.commands, name)
	}
}

func (d *harnessView) clearCommands() {
	d.commands = nil
	d.queuedUpdate = nil
}

func (c *center) unqueueCommand() {
	d := c.chat.direct
	if n := len(d.commands); n > 0 {
		if d.commands[n-1] == "update" {
			d.queuedUpdate = nil
		}
		c.notice = "Removed /" + d.commands[n-1]
		d.commands = d.commands[:n-1]
	}
}

func (d *harnessView) commandPreview() string {
	if len(d.commands) == 1 && d.queuedUpdate != nil {
		return "Queued · /update when idle · /unqueue cancels"
	}
	title := "Queued"
	if n := len(d.commands); n > 1 {
		title = fmt.Sprintf("Queued ×%d", n)
	}
	return title + " · /" + strings.Join(d.commands, " → /")
}

// Wait for the composer and any open prompt to be free. A short quiet
// interval also lets the input loop drain keystrokes before opening a new
// confirmation. The next command must wait for that confirmation to close.
func (a *terminalApp) commandReady() bool {
	if a.partner == nil || a.active != a.partner || a.native || a.discardPaste || a.mouse.down || a.partner.pasting {
		return false
	}
	ch := a.partner.chat
	d := ch.direct
	if d.outline != nil && d.outline.focus {
		return false
	}
	if len(d.commands) > 0 && d.commands[0] == "update" {
		if ch.pausedIdea != nil || a.workspace.picking || a.dock.focus || a.dock.review != nil || a.dock.closing || a.dock.pasting || a.dock.dragging || d.question != nil || d.signIn != nil || d.clarify != nil {
			return false
		}
	}
	return len(d.commands) > 0 && !ch.pendingTurn() && !d.stopping && ch.menu == nil && ch.inspect == nil && ch.draft.GetTextLength() == 0 && d.session.Pending() == 0 && d.restart == nil
}

func (a *terminalApp) runQueuedCommand() {
	if !a.commandReady() {
		return
	}
	c := a.partner
	d := c.chat.direct
	name := d.commands[0]
	d.commands = d.commands[1:]
	c.notice = ""
	// A queued restart is always last. Never resolve a different target
	// after the user selected it, even if a new install races this turn.
	if name == "update" {
		target := d.queuedUpdate
		d.queuedUpdate = nil
		if target != nil {
			if err := c.chat.resumeInstalled(*target); err != nil {
				c.notice = err.Error()
			}
		}
		return
	}
	// Other queued commands still go through their ordinary reviews.
	if queueableCommand(name) {
		c.harnessCommand(name, c.chat.editing)
	}
}

const commandPause = 450 * time.Millisecond
