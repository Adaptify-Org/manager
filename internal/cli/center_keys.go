package cli

import (
	"strings"

	"github.com/gdamore/tcell/v2"

	"manager/internal/board"
)

// Freeze the selected row while editing or confirming. OperatorNeed checks
// the original ID and binding under the registry lock at submission.
func (c *center) handle(event tcell.Event) bool {
	if c.chat != nil && c.chatInput(event) {
		return false
	}
	if paste, ok := event.(*tcell.EventPaste); ok {
		c.pasting = paste.Start()
		c.pendingG, c.count = false, 0
		if !c.pasting && c.editor != nil {
			if c.invalidPaste {
				c.notice = "Paste one line up to 512 bytes."
			} else {
				c.editor.PasteHandler()(string(c.paste), nil)
			}
		}
		c.invalidPaste = false
		c.paste = nil
		return false
	}
	k, ok := event.(*tcell.EventKey)
	if !ok {
		return false
	}
	if c.pasting {
		if c.editor != nil {
			if k.Key() != tcell.KeyRune || len(c.paste) >= 512 {
				c.invalidPaste = true
			} else {
				c.paste = append(c.paste, k.Rune())
			}
		}
		return false
	}
	c.notice = ""
	if k.Key() == tcell.KeyCtrlC {
		if c.chat != nil && c.chat.direct != nil && c.chat.run != nil {
			return c.chatKey("x")
		}
		return true
	}
	if c.chat != nil && c.chat.menu != nil {
		return c.menuKey(k)
	}
	if c.editor != nil {
		switch k.Key() {
		case tcell.KeyEscape:
			c.editor = nil
			c.scope = ""
			c.refresh()
		case tcell.KeyEnter:
			c.submit()
		default:
			c.editor.InputHandler()(k, nil)
		}
		return false
	}
	key := k.Name()
	if k.Key() == tcell.KeyRune {
		key = string(k.Rune())
	}
	if c.confirm {
		c.confirm = false
		if key == "y" {
			if c.selected().goal {
				c.changeGoal(c.action, c.selected().id, "")
				return false
			}
			id := c.selected().id
			c.post("Resolved", board.Input{Resolve: &id})
		}
		return false
	}
	if c.problem != "" && !c.help && key != "q" && key != "Esc" && key != "h" {
		c.pendingG, c.count = false, 0
		return false
	}
	if c.chat == nil && c.task == nil && !c.help && !c.detail && key == "i" {
		c.pendingG = false
		c.count = 0
	}
	if c.pendingG {
		c.pendingG = false
		switch key {
		case "g", "t", "T":
			key = "g" + key
		default:
			c.count = 0
			return false
		}
	} else if key == "g" {
		c.pendingG = true
		return false
	} else if k.Key() == tcell.KeyRune && k.Rune() >= '0' && k.Rune() <= '9' {
		c.count = min(9999, c.count*10+int(k.Rune()-'0'))
		return false
	}
	count := c.count
	c.count = 0
	switch k.Key() {
	case tcell.KeyCtrlU:
		key = "halfUp"
	case tcell.KeyCtrlD:
		key = "halfDown"
	}
	if c.chat == nil && c.client == nil && c.task == nil && !c.confirm && c.editor == nil {
		if key == "Left" {
			key = "h"
		} else if key == "Right" {
			key = "l"
		}
	}
	if c.motion(key, count) {
		return false
	}
	if count != 0 {
		return false
	}
	if c.chat != nil {
		return c.chatKey(key)
	}
	if c.task != nil {
		c.taskKey(key)
		return false
	}
	if c.help {
		if key == "?" || key == "h" || key == "Esc" || key == "q" {
			c.help = false
		}
		return false
	}
	row := c.selected()
	switch key {
	case "q":
		return true
	case "I":
		if c.client == nil && !c.detail && (c.issues || len(c.unavailable) > 0) {
			c.issues = !c.issues
			c.filter = ""
			c.refresh()
		}
	case "p":
		if c.options.global && c.client == nil && !c.detail && !c.issues && c.filter == "" {
			if err := c.initialChat(); err != nil {
				c.notice = err.Error()
			}
		}
	case "w":
		if len(row.workProjects) == 1 {
			if err := c.workBoard(row.team, row.title, row.workProjects[0]); err != nil {
				c.notice = err.Error()
			}
		} else if len(row.workProjects) > 1 {
			c.edit("Work project")
		}
	case "c":
		if c.client != nil || row.canRun {
			c.openChat()
		}
	case "t":
		if c.client != nil && !c.detail || c.client == nil && row.canRun {
			c.edit("Task")
		}
	case "?":
		c.help, c.helpScroll = true, 0
	case "Esc", "h":
		switch {
		case c.detail:
			c.detail = false
			c.scroll = 0
		case c.filter != "":
			c.filter = ""
			c.refresh()
		case c.issues:
			c.issues = false
			c.refresh()
		case c.client != nil:
			*c = center{integrated: c.integrated, options: c.options, chats: c.chats}
			c.refresh()
		}
	case "Enter", "l":
		if row.id != "" {
			c.detail = true
		}
	case "Tab", "Right", "Left", "Backtab", "gt", "gT":
		if c.client != nil && !c.detail {
			d := 1
			if key == "Left" || key == "Backtab" || key == "gT" {
				d = 2
			}
			c.tab = (c.tab + d) % 3
			c.filter = ""
			c.refresh()
		}
	case "/", "i":
		if !c.detail {
			c.edit("Find")
		}
	case "b":
		if c.client == nil && row.canOpen {
			c.edit("Project")
		}
	case "o":
		if c.client != nil && !c.detail {
			c.edit("Goal scope")
		}
	case "P", "D", "O", "X":
		if c.detail && row.goal {
			c.action = map[string]string{"P": "park", "D": "done", "O": "reopen", "X": "forget"}[key]
			c.confirm = true
		}
	case "n":
		if c.client != nil && !c.detail {
			c.edit("Scope")
		}
	case "a", "r":
		if c.client != nil && c.tab == needsTab && c.detail {
			if key == "a" {
				c.edit("Answer")
			} else {
				c.confirm = true
			}
		}
	}
	return false
}

func (c *center) submit() {
	text := strings.TrimSpace(c.editor.GetText())
	if text == "" && c.action != "Find" {
		c.notice = "Enter a value or press Esc to cancel."
		return
	}
	row := c.selected()
	switch c.action {
	case "Work project":
		if err := c.workBoard(row.team, row.title, text); err != nil {
			c.notice = err.Error()
		}
		return
	case "Task":
		c.editor = nil
		c.draftTask(text)
		return
	case "Find":
		c.filter = text
	case "Project":
		c.scope = text
		c.edit("Workspace ID")
		return
	case "Workspace ID":
		if err := c.connect(row.team, row.title, c.scope, text); err != nil {
			c.notice = err.Error()
			return
		}
	case "Scope", "Goal scope":
		if !board.ValidScope(text) {
			c.notice = "Use a relative scope like auth/login, or . for all."
			return
		}
		c.scope = text
		if c.action == "Goal scope" {
			c.edit("Goal")
		} else {
			c.edit("Question")
		}
		return
	case "Goal":
		c.changeGoal("goal", c.scope, text)
		return
	case "Question":
		c.post("Asked", board.Input{Need: &text})
		return
	case "Answer":
		c.post("Answered", board.Input{Answer: &board.Answer{ID: row.id, Text: text}})
		return
	}
	c.editor = nil
	c.refresh()
}

func (c *center) post(success string, in board.Input) {
	mark, err := c.client.OperatorNeed(c.address, c.scope, in)
	if err != nil {
		c.notice = "Not posted: " + err.Error() + ". Esc to cancel."
		return
	}
	c.scope = ""
	c.editor = nil
	c.notice = success + " as @user"
	if mark.Kind == "resolved" {
		c.detail = false
		c.scroll = 0
	}
	if mark.Kind == "need" {
		c.tab = needsTab
		c.filter = ""
		c.rows = []centerRow{{id: mark.NeedID}}
		c.cursor = 0
	}
	if mark.Kind == "answer" {
		c.scroll = 1 << 20
	}
	c.refresh()
}

// A page is measured in visible rows, not terminal lines: narrow lists use
// two lines per item. Wrapped detail and help offsets are clamped on draw.
func (c *center) motion(key string, count int) bool {
	position := &c.cursor
	if c.chat != nil {
		position = &c.chat.scroll

		if c.chat.inspect != nil {
			position = &c.chat.inspect.scroll
		}
		if c.chat.diff != nil {
			position = &c.chat.diff.scroll
		}
	} else if c.task != nil {
		position = &c.task.scroll
	} else if c.help {
		position = &c.helpScroll
	} else if c.detail {
		position = &c.scroll
	}
	step := max(1, count)
	switch key {
	case "gg", "Home":
		*position = max(0, count-1)
	case "G", "End":
		if count == 0 {
			*position = 1 << 20
		} else {
			*position = count - 1
		}
	case "j", "Down":
		*position += step
	case "k", "Up":
		*position -= step
	case "halfDown", "halfUp":
		if count == 0 {
			step = max(1, c.pageSize/2)
		}
		if key == "halfUp" {
			step = -step
		}
		*position += step
	default:
		return false
	}
	if !c.detail && !c.help && c.task == nil && c.chat == nil {
		*position = min(*position, len(c.rows)-1)
	}

	*position = max(0, *position)
	if ch := c.chat; ch != nil && ch.direct != nil && position == &ch.scroll {
		ch.direct.follow = ch.scroll >= ch.bottom
	}
	return true
}

func (c *center) changeGoal(action, target, text string) {
	m, err := c.client.OperatorGoal(c.address, action, target, board.Proposal{Text: text})
	if err != nil {
		c.notice = "Not changed: " + err.Error()
		return
	}
	c.editor = nil
	c.scope = ""
	c.filter = ""
	c.tab = workTab
	c.detail = false
	c.scroll = 0
	c.rows = []centerRow{{id: m.GoalID}}
	c.cursor = 0
	c.refresh()
	c.notice = action + " · #" + m.GoalID
}
