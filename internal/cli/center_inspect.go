// Satisfies: S2.7.6.
package cli

import (
	"fmt"
	"strings"

	"manager/internal/direct"
)

// Session metadata belongs below the live action and tool timeline.
func (ch *centerChat) inspectPartner() string {
	d := ch.direct
	var b strings.Builder
	fmt.Fprintf(&b, "Model     %s\nRuntime   %s\nAccess    %s\n", d.session.Model, d.session.Runtime, d.session.Mode)
	if l := d.link; l != nil {
		fmt.Fprintf(&b, "Actor     %s / %s · %s\n", l.team.Display(), l.actor, strings.Join(l.tools, ", "))
	}
	if d.team != nil {
		fmt.Fprintf(&b, "Team      %s · read-only status\n", d.team.Display())
	}
	fmt.Fprintf(&b, "Session   %s · %d completed turns\n", d.session.ID, len(ch.turns))
	if len(d.localSessions) > 0 {
		fmt.Fprintf(&b, "\nLocal sessions · %d\n", len(d.localSessions))
		for _, id := range d.localSessions {
			if id == d.session.ID {
				fmt.Fprintf(&b, "● %s · here\n", id)
			} else {
				fmt.Fprintf(&b, "○ %s · open\n", id)
			}
		}
	}
	if d.build.path != "" {
		fmt.Fprintf(&b, "Build     %s\n", d.build.id())
	}
	if len(d.commands) > 0 {
		b.WriteString("\nQueued commands · /unqueue removes last\n")
		for _, cmd := range d.commands {
			fmt.Fprintf(&b, "/%s\n", cmd)
		}
	}
	fmt.Fprintf(&b, "\n%s\n", d.meter.String())
	return b.String()
}

func (c *center) toggleInspector() {
	ch := c.chat
	if ch.inspect != nil {
		if ch.inspect.live {
			ch.editing = ch.editing || ch.inspect.wasEditing
			ch.inspect = nil
			ch.direct.dock = nil
		}
		return
	}
	if ch.direct.dock != nil && ch.direct.panelOpen {
		ch.direct.dock = nil
		return
	}
	if ch.direct.taskTab != nil {
		c.openTasks()
		return
	}
	ch.openInspector()
}

func (ch *centerChat) openInspector() {
	ch.direct.taskTab = nil
	ch.direct.teamView.visible = false
	ch.direct.scanSessions()
	ch.direct.undo = false
	ch.inspect = &signatureView{page: "context", live: true, wasEditing: ch.editing}
	if ch.direct.dock != nil {
		ch.inspect.scroll = ch.direct.dock.scroll
		ch.inspect.timelineLast = ch.direct.dock.timelineLast
	}
	ch.editing = false
}

func (ch *centerChat) pendingTurn() bool {
	return ch.run != nil || len(ch.direct.batch.parts) > 0
}

func duringTurn(name string) bool {
	if strings.HasPrefix(name, "split ") {
		return true
	}
	switch name {
	case "manager", "terminal", "select", "hide", "board", "split", "save", "tasks", "answer", "login", "retry", "inspect", "context", "context full", "usage", "help", "versions", "update", "reply":
		return true
	}
	return false
}

func (d *harnessView) scanSessions() {
	if d.scanning != nil || d.build.path == "" {
		return
	}
	rows := make(chan []string, 1)
	d.scanning = rows
	go func() { ids, _ := direct.ActiveSessions(); rows <- ids }()
}
