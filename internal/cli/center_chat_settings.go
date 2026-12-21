// Satisfies: S2.7.6. Local chat controls, never model prompts.
package cli

import (
	"strings"
)

func chatSetting(name string) bool {
	return !strings.ContainsAny(name, "\r\n\t") && (name == "clear" || name == "effort" || strings.HasPrefix(name, "effort "))
}

func effortChoices(query, current string, levels []string) []chatCommand {
	prefix := strings.TrimSpace(strings.TrimPrefix(query, "effort "))
	var rows []chatCommand
	for _, level := range append(levels, "default") {
		if !strings.HasPrefix(level, prefix) {
			continue
		}
		label := ""
		if level == current {
			label = "current"
		} else if level == "max" {
			label = "model-specific"
		} else if level == "default" {
			label = "reset"
		}
		rows = append(rows, chatCommand{"effort " + level, label, ""})
	}
	return rows
}

func (c *center) effortCommand(name string, editing bool) {
	ch := c.chat
	d := ch.direct
	current := d.session.Effort()
	if current == "" {
		c.notice = "Effort unavailable on this connection"
		return
	}
	if name == "effort" {
		m := &chatMenu{wasEditing: editing, wasDocked: d.dock != nil, queueMode: ch.pendingTurn() || len(d.commands) > 0, query: "effort "}
		for i, cmd := range effortChoices(m.query, current, d.session.EffortChoices()) {
			if cmd.name == "effort "+current {
				m.index = i
			}
		}
		ch.menu, ch.editing = m, false
		return
	}
	if err := d.session.SetEffort(strings.TrimPrefix(name, "effort ")); err != nil {
		c.notice = err.Error()
		return
	}
	c.notice = "Reasoning effort · " + d.session.Effort()
}

func (ch *centerChat) clearBlocker() string {
	d := ch.direct
	switch {
	case ch.pendingTurn() || d.stopping || len(d.commands) > 0 || d.session.Pending() != 0 || d.restart != nil:
		return "Finish queued work before clearing"
	case d.question != nil || d.signIn != nil || d.clarify != nil:
		return "Finish the pending review first"
	case d.session.Mode == "Private Git copy":
		return "Private Git copy · start a new session instead"
	}
	return ""
}

func (c *center) reviewClear(editing bool) {
	ch := c.chat
	d := ch.direct
	if reason := ch.clearBlocker(); reason != "" {
		c.notice = reason
		return
	}
	d.inspection = "Start with empty context on the same model. Your draft, files, Board and terminal jobs stay in place."
	if d.session.ID == "ephemeral" {
		d.inspection += "\n\nThis ephemeral conversation cannot be restored."
	} else {
		d.inspection += "\n\nReopen the previous chat with /sessions."
	}
	if d.session.Mode == "Live Bash" {
		d.inspection += "\nLive Bash stays enabled. Undo history and sharing grants reset."
	}
	ch.inspect = &signatureView{page: "context", clearChat: true, wasEditing: editing}
	ch.editing = false
}

func (c *center) clearChat() {
	ch := c.chat
	v, d := ch.inspect, ch.direct
	if reason := ch.clearBlocker(); reason != "" {
		v.notice = reason
		return
	}
	if err := d.session.SavePanel(d.panelLayout()); err != nil {
		v.notice = err.Error()
		return
	}
	if err := d.session.Clear(); err != nil {
		v.notice = err.Error()
		return
	}
	// The Board and personal Manager are independent of this transcript.
	idea, personal := ch.pausedIdea, d.personal
	ch.reloadHarness()
	ch.pausedIdea, d.personal = idea, personal
	if d.dockView != nil {
		for _, tab := range d.dockView.tabs {
			tab.access, tab.grantID, tab.grantModel = 0, "", ""
		}
	}
	ch.visibleMessage, d.inspection = "", ""
	ch.inspect, ch.editing = nil, v.wasEditing
	c.notice = "Chat cleared"
}
