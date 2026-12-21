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
	if name := d.session.ActorName(); name != "" {
		fmt.Fprintf(&b, "Actor     %s · Ctrl-b w switch · Ctrl-b d detach\n", name)
	}
	if l := d.link; l != nil {
		fmt.Fprintf(&b, "Actor     %s / %s · %s\n", l.team.Display(), l.actor, strings.Join(l.tools, ", "))
	}
	if d.team != nil {
		fmt.Fprintf(&b, "Team      %s · read-only status\n", d.team.Display())
	}
	fmt.Fprintf(&b, "Session   %s · %d completed turns\n", d.session.ID, len(ch.turns))
	if len(d.localSessions) > 0 {
		fmt.Fprintf(&b, "\nLocal sessions · %d\n", len(d.localSessions))
		for _, row := range d.localSessions {
			id := row.ID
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
	if d.session.Connection == "Claude" {
		fmt.Fprintf(&b, "\n%s\n", d.contextLine(80))
	} else {
		fmt.Fprintf(&b, "\n%s\n", d.meter.String())
	}
	return b.String()
}

func (c *center) toggleInspector() {
	ch := c.chat
	if ch.inspect != nil {
		if ch.inspect.live {
			if ch.direct.outline.visible() {
				ch.direct.outline.hidden = true
			}
			ch.editing = ch.editing || ch.inspect.wasEditing
			ch.inspect = nil
			ch.direct.dock = nil
		}
		return
	}
	if ch.direct.dock != nil && ch.direct.panelOpen {
		if ch.direct.outline.visible() {
			ch.direct.outline.hidden = true
		}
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
	if ch.direct.usage.visible {
		ch.direct.refreshUsage()
	} else if ch.direct.lab.visible {
		ch.direct.lab.refresh()
	} else {
		ch.direct.scanSessions()
	}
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
	case "effort", "manager", "terminal", "select", "hide", "chats", "board", "split", "save", "tasks", "answer", "login", "retry", "inspect", "lab", "context", "desk", "context budget", "context full", "usage", "usage all", "help", "versions", "update", "reply":
		return true
	}
	return false
}

type sessionScan struct {
	store     *direct.WorkStore
	recents   []direct.RecentChat
	recentErr error
	links     direct.WorkLog
	linksErr  error
	rows      []direct.SessionPresence
	err       error
}

func (d *harnessView) scanSessions() {
	workspace := d.workspace != nil && d.taskTab != nil
	if workspace {
		d.refreshCheckout()
	}
	if d.scanning != nil || !workspace && d.build.path == "" {
		return
	}
	rows := make(chan sessionScan, 1)
	d.scanning = rows
	store := d.workStore
	go func() {
		var r sessionScan
		if workspace {
			r.rows, r.err = direct.OpenChats()
			if store != nil {
				r.store = store
				r.recents, r.recentErr = store.RecentChats()
				r.links, r.linksErr = store.Load()
			}
		} else {
			ids, err := direct.ActiveSessions()
			r.err = err
			for _, id := range ids {
				r.rows = append(r.rows, direct.SessionPresence{ID: id})
			}
		}
		rows <- r
	}()
}
