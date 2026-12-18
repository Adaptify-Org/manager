// The overview uses ps's local checks. A board always has an explicit
// address and a pinned Inbox, never a guess based on a recent Process.
// Satisfies: S2.7.2.
package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"golang.org/x/term"

	"manager/internal/board"
	"manager/internal/driver"
	"manager/internal/project"
	"manager/runtime"
)

func (o options) centerScreen(state []byte, ready func() error, next *[]byte) error {
	if o.json || len(o.args) != 0 && len(o.args) != 3 && !((len(o.args) == 1 || len(o.args) == 2) && o.name != "") {
		return errors.New("use manager center [ACTOR PROJECT WORKSPACE_ID] or manager -p TEAM center ACTOR [WORK_PROJECT]")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("center needs a terminal; use manager ps or manager board for plain output")
	}
	c := &center{options: o}
	defer c.closeChats()
	if len(state) > 0 {
		if err := c.restoreChats(state); err != nil {
			return err
		}
	} else if len(o.args) >= 2 {
		p, err := o.project()
		if err != nil {
			return err
		}
		if len(o.args) == 2 {
			err = c.workBoard(p, o.args[0], o.args[1])
		} else {
			err = c.connect(p, o.args[0], o.args[1], o.args[2])
		}
		if err != nil {
			return err
		}
	}
	s, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err = s.Init(); err != nil {
		return err
	}
	defer s.Fini()
	ctx, cancel := interrupt()
	defer cancel()
	c.refresh()
	if len(state) == 0 && o.global && len(o.args) == 0 {
		c.notice = o.startNotice
		c.selectPreferredActor()
	} else if len(state) == 0 {
		if err := c.initialChat(); err != nil {
			return err
		}
	} else {
		c.notice = "Reloaded · i to write"
		if ready == nil {
			c.notice = "Reload failed · using old build"
		}
	}
	if ready != nil {
		if err := ready(); err != nil {
			return err
		}
	}
	app := terminalApp{dashboard: c, active: c}
	app.run(ctx, s)
	*next = c.reload
	return nil
}

type center struct {
	controls          []focusControl
	integrated        bool
	firstRow, rowStep int
	reload            []byte
	work              bool
	chat              *centerChat
	chats             map[chatKey]*centerChat
	issues            bool
	unavailable       []centerRow
	task              *centerTask

	options                                options
	client                                 *boardLink
	address                                runtime.InboxAddress
	actor                                  string
	view                                   board.View
	tab, cursor, scroll                    int
	help, pendingG                         bool
	helpScroll, pageSize, count            int
	rows                                   []centerRow
	detail, confirm, pasting               bool
	action, scope, notice, filter, problem string
	paste                                  []rune
	invalidPaste                           bool
	editor                                 *tview.InputField
}

type centerRow struct {
	goal                       bool
	workProjects               []string
	driver                     string
	canRun                     bool
	revision                   uint64
	id, title, meta, tag, body string
	team                       project.Project
	canOpen                    bool
}

func (c *center) connect(p project.Project, actor, name, id string) error {
	address, err := boardAddress(p, name, id)
	if err != nil {
		return err
	}
	box, err := openBoard(p, actor)
	if err != nil {
		return err
	}
	*c = center{integrated: c.integrated, options: c.options, chats: c.chats, client: box, address: address, actor: actor}
	return nil
}

func (c *center) selected() centerRow {
	if len(c.rows) == 0 {
		return centerRow{}
	}
	return c.rows[c.cursor]
}

func (c *center) refresh() {
	c.problem = ""
	var err error
	var rows []centerRow
	if c.client == nil {
		rows, err = c.actors()
	} else {
		c.view, err = c.client.Board(c.address, nil)
		if err == nil {
			rows = c.boardRows()
		}
	}
	if err != nil {
		if c.client != nil {
			c.view = board.View{}
			c.problem = "Board unavailable. Reopen to retry."
			c.filter = ""
		} else {
			c.notice = "Some projects unavailable. Check manager ps."
		}
	}
	if c.filter != "" {
		rows = slices.DeleteFunc(rows, func(r centerRow) bool {
			return !strings.Contains(strings.ToLower(r.title+" "+r.meta+" "+r.tag+" "+r.body), strings.ToLower(c.filter))
		})
	}
	previous := c.selected().id
	c.rows = rows
	c.cursor = slices.IndexFunc(rows, func(r centerRow) bool { return r.id == previous })
	if c.cursor < 0 {
		if c.detail && c.problem == "" {
			c.notice = "Selection no longer available."
		}
		c.cursor, c.scroll, c.detail = 0, 0, false
	}
}

func (c *center) actors() ([]centerRow, error) {
	var rows []centerRow
	var problems error
	c.unavailable = nil
	err := c.options.readProjects(func(p project.Project, r runtime.Registry) {
		sessions, e := openSessions(p.Dir)
		archived, a := archiveState(p, r, sessions)
		problems = errors.Join(problems, e, a)
		if archived && c.options.global {
			return
		}
		for _, row := range c.options.rows(p, r, sessions, archived) {
			state := row.dashboardState()
			tools := r.AccessFor(row.Actor).MCP["manager"]
			canOpen := slices.Contains(tools, "board") && slices.Contains(tools, "inbox")
			info := fmt.Sprintf("Team     %s · %s\nRole     %s · %s\nDriver   %s\nSlots    %d/%d busy", p.Display(), p.ID, row.Identity, row.Role, row.Driver, row.Active, row.Capacity)
			if row.LastRun != nil {
				info += fmt.Sprintf("\nLast     %s · %s", row.LastRun.Local().Format("02 Jan 15:04"), row.Result)
			}
			for _, id := range row.Processes {
				info += "\nProcess  " + id
			}
			if len(row.Pending) > 0 {
				info += "\n\nWaiting for permission. See manager permissions."
			}
			var workProjects []string
			if canOpen && r.Actors[row.Actor].RunnerInstances {
				workProjects = driver.DevelopmentProjects(p.Dir, row.Actor, r.Actors[row.Actor])
				if len(workProjects) > 0 {
					info += "\nWork     " + strings.Join(workProjects, ", ")
				}
			}
			rows = append(rows, centerRow{workProjects: workProjects, driver: row.Driver, id: p.ID + "/" + row.Actor, title: row.Actor, meta: p.Display() + " · " + row.Driver, tag: state, body: info, team: p, canOpen: canOpen, revision: r.Revision, canRun: r.Actors[row.Actor].Agent.ModelTask() && !r.Actors[row.Actor].RunnerInstances})
		}
	}, func(p project.Project, err error) {
		state := "unreadable"
		if strings.HasPrefix(err.Error(), "invalid registry:") {
			state = "incompatible"
		}
		body := "Registry  " + p.ID + "\n\nManager cannot load this project. Check its registration and driver versions. No migration was performed."
		c.unavailable = append(c.unavailable, centerRow{id: p.ID, title: p.Display(), meta: p.ID, tag: state, body: body})
	})
	if c.issues {
		return c.unavailable, errors.Join(err, problems)
	}
	priority := map[string]int{"permission": 3, "working": 2, "ready": 1, "online": 1}
	slices.SortStableFunc(rows, func(a, b centerRow) int { return priority[b.tag] - priority[a.tag] })
	return rows, errors.Join(err, problems)
}

const (
	needsTab = iota
	workTab
	recentTab
)

func (c *center) boardRows() []centerRow {
	var rows []centerRow
	v := c.view
	switch c.tab {
	case needsTab:
		for _, q := range v.Needs {
			if q.Kind != "need" {
				continue
			}
			body := q.Text
			n := 0
			for _, reply := range v.Needs {
				if reply.Kind == "answer" && reply.NeedID == q.NeedID {
					n++
					body += "\n\n" + reply.Actor + " · " + reply.At.Local().Format("02 Jan 15:04") + "\n" + reply.Text
				}
			}
			tag := "unanswered"
			if n == 1 {
				tag = "1 reply"
			} else if n > 1 {
				tag = fmt.Sprintf("%d replies", n)
			}
			rows = append(rows, centerRow{id: q.NeedID, title: q.Text, meta: q.Actor + " · " + q.Scope, tag: tag, body: body})
		}
	case workTab:
		for _, g := range v.Goals {
			tag := g.State
			if g.Holder != nil {
				tag = "taken"
			}
			rows = append(rows, centerRow{goal: true, id: g.GoalID, title: g.Text, meta: g.Scope + " · " + g.Actor, tag: tag, body: goalDetail(g)})
		}
		for _, m := range v.Claims {
			body := "Process  " + m.ProcessID + "\nStarted  " + m.At.Local().Format("02 Jan 15:04")
			if m.GoalID != "" {
				body += "\nGoal  #" + m.GoalID
			}
			tag := "claimed"
			for _, res := range v.Reservations {
				if res.ProcessID == m.ProcessID {
					tag = "reserved"
					body += "\nReserved  " + res.Scope
				}
			}
			rows = append(rows, centerRow{id: m.ProcessID, title: m.Scope, meta: m.Actor, tag: tag, body: m.Scope + "\n\n" + body})
		}
	case recentTab:
		for _, m := range slices.Backward(v.Notes) {
			title := m.Text
			if title == "" {
				title = "Resolved #" + m.NeedID
			}
			body := title + "\n\n" + m.At.Local().Format("02 Jan 15:04")
			if m.NeedID != "" {
				body += " · #" + m.NeedID
			}
			rows = append(rows, centerRow{id: m.At.String() + m.ProcessID + m.Kind + m.NeedID, title: title, meta: m.Actor + " · " + m.Scope, tag: m.Kind, body: body})
		}
	}
	return rows
}

func (c *center) edit(action string) {
	c.action = action
	c.editor = tview.NewInputField().SetFieldStyle(tcell.StyleDefault.Underline(true)).SetAcceptanceFunc(func(text string, _ rune) bool {
		if len(text) > 512 || strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) != -1 {
			c.notice = "One printable line, at most 512 bytes."
			return false
		}
		return true
	})
	c.editor.Focus(nil)
}
