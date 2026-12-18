package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type teamResult struct {
	team *partnerTeam
	text string
}
type teamPanel struct {
	visible bool
	text    string
	pending chan teamResult
}

func (d *harnessView) selectTeam(team *partnerTeam) {
	d.team = team
	d.taskTab = nil
	d.teamView = teamPanel{visible: team != nil}
	if team != nil {
		d.taskTab, _ = d.loadTasks()
	}
	if d.dock != nil {
		d.dock.scroll = 0
	}
	if team != nil {
		d.refreshTeam()
	}
}

func (d *harnessView) refreshTeam() {
	if d.taskTab == nil || d.team == nil || d.teamView.pending != nil {
		return
	}
	result := make(chan teamResult, 1)
	d.teamView.pending = result
	team, ctx := d.team, d.ctx
	go func() { result <- teamResult{team, team.panelText(ctx)} }()
}

func (team *partnerTeam) panelText(ctx context.Context) string {
	data, err := team.status(ctx)
	var actors []partnerActor
	if err != nil || json.Unmarshal([]byte(data), &actors) != nil {
		return "Status unavailable. Select again with /team NAME."
	}
	var rows strings.Builder
	if len(actors) == 0 {
		return "No registered Actors"
	}
	fmt.Fprintf(&rows, "%d Actors", len(actors))
	for _, a := range actors {
		fmt.Fprintf(&rows, "\n%s · %s", a.Actor, a.State)
		if a.Active > 0 {
			fmt.Fprintf(&rows, " · %d/%d active", a.Active, a.Capacity)
		}
		if a.Pending > 0 {
			fmt.Fprintf(&rows, " · %d pending", a.Pending)
		}
	}
	return rows.String()
}

const (
	agentTab = iota
	boardTab
)

var panelLabels = []string{"Agent", "Board"}

func (d *harnessView) panelTab() int {
	if d.taskTab != nil {
		return boardTab
	}

	return agentTab
}

func (ch *centerChat) panelTabsAvailable() bool {
	if ch.direct == nil || ch.inspect != nil && (!ch.inspect.live || ch.inspect.filter != nil) {
		return false
	}
	if ch.menu == nil {
		return true
	}
	m := ch.menu.tasks
	return m != nil && m.editor == nil && m.review == "" && m.picker == nil
}

func (c *center) selectPanel(tab int) {
	ch := c.chat
	if !ch.panelTabsAvailable() {
		return
	}
	d := ch.direct
	if tab == boardTab {
		if ch.menu == nil {
			c.openTasks()
		}
		return
	}
	if ch.menu != nil {
		ch.closeTasks()
	}
	d.taskTab = nil
	d.teamView.visible = false
	if ch.inspect == nil {
		ch.openInspector()
	}
	d.refreshTeam()
}
