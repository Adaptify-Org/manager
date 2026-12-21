package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/internal/board"
	"manager/internal/project"
	"manager/runtime"
)

// An application can view the board and choose a subscription for its
// bound Actor. Only the live Process can publish a note.
// Satisfies: S1.7.3.
func addBoard(server *mcp.Server, box *runtime.Inbox) {
	type input struct {
		runtime.InboxAddress
		Watch *string `json:"watch,omitempty"`
	}
	inboxTool(server, &mcp.Tool{Name: "board", Description: "Read goals, claims, reservations, open needs, answers and notes for project and workspace_id. Set watch to a scope for inbox updates, . for all or empty to stop."},
		func(_ context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
			view, err := box.Board(in.InboxAddress, in.Watch)
			return nil, view, err
		})
}

const boardUsage = "use manager board ACTOR PROJECT WORKSPACE_ID [needs | need SCOPE | answer ID | resolve ID | goals | goal SCOPE | park ID | reopen ID | done ID | forget ID] [--json]"

// An explicit shortcut, not the last-used board or a private work checkout.
func boardAddress(team project.Project, name, id string) (runtime.InboxAddress, error) {
	if id == "shared" {
		id = fmt.Sprintf("%x", sha256.Sum256([]byte("manager-shared-v1:"+team.ID+":"+name)))
	}
	return runtime.BoardAddress(name, id)
}

func (o options) board() error {
	if len(o.args) == 4 && o.args[3] == "pin" || len(o.args) == 1 && o.args[0] == "unpin" {
		return o.pinBoard()
	}
	if len(o.args) < 3 || len(o.args) > 5 || len(o.args) == 4 && o.args[3] != "needs" && o.args[3] != "goals" {
		return errors.New(boardUsage)
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	address, err := boardAddress(p, o.args[1], o.args[2])
	if err != nil {
		return err
	}
	box, err := openBoard(p, o.args[0])
	if err != nil {
		return err
	}
	if len(o.args) == 5 {
		return o.postMark(box.Inbox, address)
	}
	view, err := box.Board(address, nil)
	if err != nil {
		return err
	}
	if len(o.args) == 4 && o.args[3] == "goals" {
		if o.json {
			if view.Goals == nil {
				view.Goals = []board.Goal{}
			}
			return output(view.Goals)
		}
		fmt.Printf("%s  %d goals\n", address.Project, len(view.Goals))
		for _, g := range view.Goals {
			fmt.Println(goalDetail(g))
		}
		return nil
	} else if len(o.args) == 4 {
		if o.json {
			if view.Needs == nil {
				view.Needs = []board.Mark{}
			}
			return output(view.Needs)
		}
		view = board.View{Needs: view.Needs}
	} else if o.json {
		return output(view)
	}
	open := 0
	for _, m := range view.Needs {
		if m.Kind == "need" {
			open++
		}
	}
	fmt.Printf("%s  %d open needs", address.Project, open)
	if len(o.args) == 3 {
		fmt.Printf("  %d active claims  %d recent notes", len(view.Claims), len(view.Notes))
	}
	fmt.Println()
	if view.Watching != "" {
		fmt.Printf("%s watches %s\n", o.args[0], view.Watching)
	}
	if len(view.Goals) > 0 {
		fmt.Printf("%d goals\n", len(view.Goals))
		for _, g := range view.Goals {
			fmt.Println(goalDetail(g))
		}
	}
	if len(view.Claims)+len(view.Notes)+len(view.Needs) == 0 {
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SCOPE\tAUTHOR\tWORK\tNEED ID\tPROCESS\tUTC\tNOTE")
	printMark := func(m board.Mark) {
		actor := m.Actor
		if m.To != "" {
			actor += " → " + m.To
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Scope, actor, m.Kind, m.NeedID, m.ProcessID, m.At.UTC().Format(time.DateTime), m.Text)
	}
	for _, question := range view.Needs {
		if question.Kind != "need" {
			continue
		}
		printMark(question)
		for _, reply := range view.Needs {
			if reply.Kind == "answer" && reply.NeedID == question.NeedID {
				printMark(reply)
			}
		}
	}
	for _, m := range view.Claims {
		printMark(m)
	}
	for _, m := range view.Reservations {
		printMark(m)
	}
	for i := len(view.Notes) - 1; i >= 0; i-- {
		printMark(view.Notes[i])
	}
	return w.Flush()
}

func (o options) postMark(box *runtime.Inbox, address runtime.InboxAddress) error {
	action, target := o.args[3], o.args[4]
	var scope string
	var in board.Input
	switch action {
	case "need", "answer", "goal":
		// Never put a question or answer in argv or echo it by default.
		input := io.LimitReader(os.Stdin, 515)
		var raw []byte
		var err error
		if info, e := os.Stdin.Stat(); e == nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(os.Stderr, "Shared board (one line, no secrets): ")
			raw, err = bufio.NewReader(input).ReadBytes('\n')
		} else {
			raw, err = io.ReadAll(input)
		}
		if err != nil || len(raw) == 515 {
			return errors.New("expected one line up to 512 bytes on stdin")
		}
		text := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
		if action == "goal" {
			return o.postGoal(box, address, action, target, text)
		}
		if action == "need" {
			scope = target
			in.Need = &text
		} else {
			in.Answer = &board.Answer{ID: target, Text: text}
		}
	case "park", "done", "reopen", "forget":
		return o.postGoal(box, address, action, target, "")
	case "resolve":
		in.Resolve = &target
	default:
		return errors.New(boardUsage)
	}
	mark, err := box.OperatorNeed(address, scope, in)
	if err != nil {
		return err
	}
	if o.json {
		return output(mark)
	}
	fmt.Println(mark.Kind, mark.NeedID)
	return nil
}

type boardLink struct {
	*runtime.Inbox
	host     *runtime.Host
	revision uint64
	team     project.Project
}

func openBoard(p project.Project, actor string) (*boardLink, error) {
	r, err := runtime.Read(p.Dir)
	if err != nil {
		return nil, err
	}
	h, err := open(p)
	if err != nil {
		return nil, err
	}
	box := h.OpenInbox(&r, actor)
	if !box.SupportsBoard() {
		return nil, errors.New("board unavailable for this Actor")
	}
	return &boardLink{box, h, r.Revision, p}, nil
}

func (o options) postGoal(box *runtime.Inbox, address runtime.InboxAddress, action, target, text string) error {
	m, err := box.OperatorGoal(address, action, target, board.Proposal{Text: text})
	if err != nil {
		return err
	}
	if o.json {
		return output(m)
	}
	fmt.Println(m.Kind, m.GoalID)
	return nil
}

func goalDetail(g board.Goal) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%s · %s · %s · %s", g.GoalID, g.State, g.Scope, g.Actor)
	if g.Parent != "" {
		fmt.Fprintf(&b, " · from #%s", g.Parent)
	}
	if g.Holder != nil {
		fmt.Fprintf(&b, "\nTaken by %s · %s", g.Holder.Actor, g.Holder.ProcessID)
	}
	fmt.Fprintf(&b, "\n%s", g.Text)
	for _, m := range g.Evidence {
		fmt.Fprintf(&b, "\n  %s · %s · %s", m.Kind, m.Actor, m.Text)
	}
	return b.String()
}
