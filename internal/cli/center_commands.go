// Slash commands are a local menu, never part of a provider prompt.
// Satisfies: S2.7.3.
package cli

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"

	"manager/internal/driver"
)

type chatMenu struct {
	readOnly           bool // keep choices stable if a turn finishes while the menu is open
	wasEditing, search bool
	query              string
	index              int
	models             []partnerModel // nil in the command list
	providerIDs        []string       // direct harness picker; empty when catalog unavailable
	catalogError       string
}

type chatCommand struct{ name, description, key string }

func (ch *centerChat) commands() []chatCommand {
	if ch.direct != nil {
		q := strings.ToLower(ch.menu.query)
		var matches []chatCommand
		if ch.menu.readOnly || ch.pendingTurn() {
			for _, cmd := range harnessCommands {
				if duringTurn(cmd.name) && strings.HasPrefix(cmd.name, q) {
					matches = append(matches, cmd)
				}
			}
			return matches
		}
		if ch.menu.providerIDs != nil {
			for _, id := range ch.menu.providerIDs {
				if strings.Contains(strings.ToLower(id), q) {
					label := id
					if id == ch.direct.session.Model {
						label += " · current"
					}
					matches = append(matches, chatCommand{"model " + id, label, ""})
				}
			}
			if id := strings.TrimSpace(ch.menu.query); id != "" && len(matches) == 0 {
				matches = append(matches, chatCommand{"model " + id, "Use exact ID: " + id + " · not listed", ""})
			}
			return matches
		}
		if ch.direct.sessions != nil {
			for _, row := range ch.direct.sessions {
				if strings.Contains(strings.ToLower(row.String()), q) {
					matches = append(matches, chatCommand{"resume " + row.ID, row.String(), ""})
				}
			}
			return matches
		}
		if q == "exit" {
			q = "quit"
		}
		if strings.HasPrefix(q, "model ") {
			id := strings.TrimSpace(ch.menu.query[len("model "):])
			if id != "" {
				return []chatCommand{{"model " + id, "Use exact ID · fresh chat", ""}}
			}
			q = "model"
		}
		for _, cmd := range harnessCommands {
			if strings.HasPrefix(cmd.name, q) {
				matches = append(matches, cmd)
			}
		}
		if ch.direct.session.CanInspectTeam() {
			if strings.HasPrefix(q, "team ") {
				target := strings.TrimSpace(ch.menu.query[len("team "):])
				return []chatCommand{{"team " + target, "Read Actor status · off to disable", ""}}
			}
			if strings.HasPrefix("team", q) {
				matches = append(matches, chatCommand{"team", "Type /team NAME for Actor status", ""})
			}
		}
		if ch.direct.session.Mode == "Live Bash" && strings.HasPrefix("undo", q) {
			matches = append(matches, chatCommand{"undo", "Review last turn’s file changes", ""})
		}
		for _, skill := range ch.direct.session.Skills() {
			name := "skill " + skill.Name
			if strings.HasPrefix(name, q) {
				matches = append(matches, chatCommand{name, skill.Description, ""})
			}
		}
		return matches
	}
	commands := []chatCommand{
		{"model", "All partner models", "m"},
		{"gpt", "GPT via Codex", ""},
		{"claude", "Claude models", ""},
		{"skill", "Hint for one turn", ""},
		{"signature", "Guidance & history", ""},
		{"context", "Inspect replay & usage", ""},
		{"new", "Reset chat · confirm", "N"},
	}
	if ch.key.work {
		commands = append(commands, chatCommand{"diff", "Review private edits", "d"})
	}
	if ch.peer != "" {
		commands = append(commands, chatCommand{"helper", "Toggle one helper", "s"})
	}
	if ch.link == nil {
		commands = append(commands, chatCommand{"actors", "Browse team actors", "h"})
	} else {
		commands = append(commands, chatCommand{"board", "Open shared board", "h"})
	}
	commands = append(commands, chatCommand{"reload", "Load rebuilt Manager", "R"}, chatCommand{"help", "All chat commands", ""})
	name, _, _ := strings.Cut(strings.ToLower(ch.menu.query), " ")
	if name == "skills" {
		name = "skill"
	}
	if name == "codex" {
		name = "gpt"
	}
	var matches []chatCommand
	for _, cmd := range commands {
		if strings.HasPrefix(cmd.name, name) {
			matches = append(matches, cmd)
		}
	}
	return matches
}

func (ch *centerChat) drawCommands(put func(int, tcell.Style, string), accent tcell.Style, h int) {
	menu := ch.menu
	items := ch.commands()
	normal := tcell.StyleDefault
	if menu.providerIDs != nil {
		put(1, accent, "◆  Models   "+menu.query+"▏")
		put(2, normal.Dim(true), "Current: "+ch.direct.session.Model)
	} else if ch.direct != nil && ch.direct.sessions != nil {
		put(1, accent, "◆  Sessions   "+menu.query+"▏")
	} else {
		put(1, accent, "◆  Commands   /"+menu.query+"▏")
	}
	limit := h - 6
	start := max(0, menu.index-limit+1)
	if len(items) == 0 {
		if menu.providerIDs != nil {
			put(3, normal, menu.catalogError+" · type exact ID")
		} else {
			put(3, normal, "No matching command")
		}
	}
	for i := start; i < min(len(items), start+limit); i++ {
		cmd := items[i]
		prefix, style := "  ", normal
		if i == menu.index {
			prefix, style = "› ", accent
		}
		if menu.providerIDs != nil || ch.direct != nil && ch.direct.sessions != nil {
			put(3+i-start, style, prefix+cmd.description)
			continue
		}
		pad := 7
		if ch.direct != nil {
			pad = 15
		}
		put(3+i-start, style, fmt.Sprintf("%s/%-*s %s", prefix, pad, cmd.name, cmd.description))
	}
	if menu.readOnly {
		put(h-3, normal, "Read-only · Esc to return to chat")
	} else if menu.providerIDs != nil {
		put(h-3, normal.Dim(true), "Type to filter or use /model ID directly")
	} else if ch.direct == nil && len(items) == 1 && items[0].name == "skill" {
		put(5, normal, "/skill regression testing")
		put(6, normal, "/skill off   Clear the hint")
		if !driver.ValidSkillHint(strings.TrimSpace(strings.TrimPrefix(menu.query, "skill "))) && utf8.RuneCountInString(menu.query) > 86 {
			put(h-3, accent, "Too long · 80 characters max")
		} else {
			put(h-3, normal.Dim(true), "Optional · 80 characters max")
		}
	} else {
		put(h-3, normal.Dim(true), "// literal slash · local only")
	}
	put(h-2, normal.Dim(true), "↑↓ move   Enter choose   Esc back")
}

func (ch *centerChat) openCommands() {
	if ch.inspect != nil && ch.inspect.live {
		ch.inspect = nil
	}
	ch.menu = &chatMenu{wasEditing: ch.editing, readOnly: ch.direct != nil && ch.pendingTurn()}
	ch.editing = false
}

// Modal input is separate from the composer and Vim prefix state. In
// particular, paste, unknown commands and Enter on no matches cannot send.
func (c *center) menuKey(k *tcell.EventKey) bool {
	ch := c.chat
	m := ch.menu
	if ch.direct != nil && ch.direct.sessions != nil {
		defer func() {
			if ch.menu != m {
				ch.direct.sessions = nil
			}
		}()
	}
	key := k.Name()
	if k.Key() == tcell.KeyRune {
		key = string(k.Rune())
	}
	typing := m.models == nil || m.search
	limit := 140
	if ch.direct != nil && (m.providerIDs != nil || strings.HasPrefix(strings.ToLower(m.query), "model ")) {
		limit = 518
	}
	if k.Key() == tcell.KeyEscape || !typing && (key == "h" || key == "q" || key == "m") {
		ch.menu = nil
		ch.editing = m.wasEditing
		return false
	}
	var n int
	if m.models != nil {
		n = len(m.matchingModels())
	} else {
		n = len(ch.commands())
	}
	switch {
	case k.Key() == tcell.KeyEnter || !typing && key == "l":
		if n == 0 {
			return false
		}
		if m.models != nil {
			ch.menu = nil
			if err := c.choosePartner(m.matchingModels()[m.index]); err != nil {
				c.notice = "Partner unavailable · reopen chat"
				ch.editing = m.wasEditing
			}
			return false
		}
		cmd := ch.commands()[m.index]
		ch.menu = nil
		if ch.direct != nil {
			return c.harnessCommand(cmd.name, m.wasEditing)
		}
		_, arg, _ := strings.Cut(m.query, " ")
		arg = strings.TrimSpace(arg)
		if arg != "" && cmd.name != "model" && cmd.name != "skill" {
			ch.menu = m
			return false
		}
		switch cmd.name {
		case "context":
			ch.inspectContext(m.wasEditing)
		case "signature":
			ch.inspectSignature(m.wasEditing)
		case "skill":
			if arg == "" {
				m.query = "skill "
				m.index = 0
				ch.menu = m
				return false
			}
			if !driver.ValidSkillHint(arg) {
				ch.menu = m
				return false
			}
			if strings.EqualFold(arg, "off") {
				arg = ""
			}
			ch.skillHint = arg
			ch.editing = true
		case "model":
			c.openModels(arg, m.wasEditing)
		case "gpt", "claude":
			c.openModels(cmd.name, m.wasEditing)
		case "help":
			ch.menu = &chatMenu{wasEditing: m.wasEditing}
		default:
			return c.chatKey(cmd.key)
		}
	case k.Key() == tcell.KeyDown || k.Key() == tcell.KeyTab || k.Key() == tcell.KeyCtrlN || !typing && key == "j":
		m.index++
	case k.Key() == tcell.KeyUp || k.Key() == tcell.KeyBacktab || k.Key() == tcell.KeyCtrlP || !typing && key == "k":
		m.index--
	case k.Key() == tcell.KeyCtrlD:
		m.index += max(1, c.pageSize/2)
	case k.Key() == tcell.KeyCtrlU:
		m.index -= max(1, c.pageSize/2)
	case !typing && (key == "G" || key == "End"):
		m.index = n - 1
	case !typing && (key == "g" || key == "Home"):
		m.index = 0
	case !typing && key == "/":
		m.search = true
		m.query = ""
		m.index = 0
	case typing && (k.Key() == tcell.KeyBackspace2 || k.Key() == tcell.KeyBackspace):
		if m.query == "" {
			if m.models != nil {
				m.search = false
			} else {
				ch.menu = nil
				ch.editing = m.wasEditing
			}
			return false
		}
		q := []rune(m.query)
		m.query = string(q[:len(q)-1])
		m.index = 0
	case m.models == nil && m.providerIDs == nil && key == "/" && m.query == "" && (ch.direct == nil || ch.direct.sessions == nil):
		ch.menu = nil
		ch.editing = true
		ch.draft.InputHandler()(k, nil)
		return false
	case typing && k.Key() == tcell.KeyRune && unicode.IsPrint(k.Rune()) && utf8.RuneCountInString(m.query) < limit:
		m.query += key
		m.index = 0
	}
	m.index = max(0, min(m.index, n-1))
	return false
}
