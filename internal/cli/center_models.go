package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"manager/internal/driver"
	"manager/runtime"
)

func (ch *centerChat) loadModels() {
	r, err := runtime.ReadStatus(ch.team.Dir)
	if err != nil || r.Revision != ch.revision {
		return
	}
	ch.profile = driver.ResidentBinding(ch.team.Dir, ch.key.actor, r.Actors[ch.key.actor])
	ch.models = driver.ModelChoices(ch.team.Dir, ch.key.actor, r.Actors[ch.key.actor])
	if len(ch.models) > 0 {
		ch.model = ch.models[0]
	}
}

type partnerModel struct {
	actor  string
	choice driver.ModelChoice
}

// Model grants are profile-specific. A different actor always means a
// different chat, even if it happens to support the very same model.
func (ch *centerChat) partnerModels() []partnerModel {
	r, err := runtime.ReadStatus(ch.team.Dir)
	if err != nil || r.Revision != ch.revision {
		return nil
	}
	names := slices.Sorted(maps.Keys(r.Actors))
	var out []partnerModel
	for _, name := range names {
		a := r.Actors[name]
		if !a.Agent.ModelTask() || ch.link == nil && a.RunnerInstances {
			continue
		}
		if ch.link != nil {
			tools := r.AccessFor(name).MCP["manager"]
			if !slices.Contains(tools, "board") || !slices.Contains(tools, "inbox") {
				continue
			}
		}
		if ch.key.work && (!a.RunnerInstances || !slices.Contains(driver.DevelopmentProjects(ch.team.Dir, name, a), ch.key.address.Project)) {
			continue
		}
		for _, choice := range driver.ModelChoices(ch.team.Dir, name, a) {
			out = append(out, partnerModel{name, choice})
		}
	}
	return out
}

// Construct the destination first. A failed switch must not leave the
// operator in another board, silently change profiles, or move a draft.
func (c *center) choosePartner(m partnerModel) error {
	ch := c.chat
	r, err := runtime.ReadStatus(ch.team.Dir)
	if err != nil || r.Revision != ch.revision {
		return errReload
	}
	a, ok := r.Actors[m.actor]
	if !ok || !slices.Contains(driver.ModelChoices(ch.team.Dir, m.actor, a), m.choice) {
		return errReload
	}
	key := ch.key
	key.actor = m.actor
	if prior := c.chats[key]; prior != nil && (prior.revision != ch.revision || prior.profile != driver.ResidentBinding(ch.team.Dir, m.actor, a)) {
		return errReload
	}
	if m.actor != ch.key.actor {
		next := &center{integrated: c.integrated, options: c.options, chats: c.chats}
		if ch.link != nil {
			if err := next.connect(ch.team, m.actor, key.address.Project, string(key.address.WorkspaceID)); err != nil {
				return err
			}
			next.work = key.work
		}
		next.refresh()
		if next.problem != "" {
			return errReload
		}
		if next.client == nil {
			next.cursor = slices.IndexFunc(next.rows, func(row centerRow) bool {
				return row.team.ID == key.teamID && row.title == m.actor && row.canRun && row.revision == ch.revision
			})
			if next.cursor < 0 {
				return errReload
			}
		} else if next.client.revision != ch.revision {
			return errReload
		}
		next.openChat()
		if next.chat == nil || next.chat.key != key || !slices.Contains(next.chat.models, m.choice) {
			return errReload
		}
		ch.split = false
		*c = *next
		c.notice = "Switched · separate conversation"
	}
	c.chat.model = m.choice
	c.chat.mustChoose = false
	if err := c.chat.rememberModel(); err != nil {
		c.notice = "Selected · could not save preference"
	}
	c.chat.editing = true
	return nil
}

func (c *center) openModels(filter string, editing bool) {
	ch := c.chat
	options := ch.partnerModels()
	if len(options) == 0 {
		c.notice = "Models unavailable"
		ch.editing = editing
		return
	}
	menu := &chatMenu{models: options, query: filter, wasEditing: editing}
	ch.menu = menu
	if filter == "" {
		menu.index = max(0, slices.IndexFunc(options, func(m partnerModel) bool { return m.actor == ch.key.actor && (ch.mustChoose || m.choice == ch.model) }))
	}
}

func (menu *chatMenu) matchingModels() []partnerModel {
	if menu.query == "" {
		return menu.models
	}
	var found []partnerModel
	for _, m := range menu.models {
		if strings.Contains(strings.ToLower(m.actor+" "+m.choice.Model), strings.ToLower(menu.query)) {
			found = append(found, m)
		}
	}
	return found
}

func (ch *centerChat) drawModels(put func(int, tcell.Style, string), accent tcell.Style, width, h int) {
	menu := ch.menu
	rows := menu.matchingModels()
	normal := tcell.StyleDefault
	title := fmt.Sprintf("◆  Models  %d/%d", min(menu.index+1, len(rows)), len(rows))
	if menu.search || menu.query != "" {
		title += "   /" + menu.query
	}
	put(1, accent, title)
	limit := h - 6
	start := max(0, menu.index-limit+1)
	for i := start; i < min(len(rows), start+limit); i++ {
		m := rows[i]
		prefix, style := "  ", normal
		if i == menu.index {
			prefix, style = "› ", accent
		}
		if m.choice == ch.model && m.actor == ch.key.actor {
			prefix += "● "
		} else {
			prefix += "  "
		}
		label := m.choice.Model
		if 12+len(label) > width {
			label = modelLabel(label)
		}
		if 12+len(label) > width {
			put(3+i-start, style, prefix+label)
		} else {
			put(3+i-start, style, fmt.Sprintf("%s%-7s %s", prefix, m.actor, label))
		}
	}
	note := "Same history, workspace and tools"
	if len(rows) == 0 {
		note = "No match · / to search"
	} else if rows[menu.index].actor != ch.key.actor {
		note = "Switch partner · separate history"
		if ch.key.work {
			note = "Separate chat and working copy"
		}
	}
	put(h-3, normal.Dim(true), note)
	hint := "j/k move  / find  Enter pick  Esc"
	if menu.search {
		hint = "Type to filter  ↑↓ move  Enter pick"
	}
	put(h-2, normal.Dim(true), hint)
}
func modelLabel(model string) string { _, slug, _ := strings.Cut(model, "/"); return slug }
