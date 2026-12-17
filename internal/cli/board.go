package cli

import (
	"bufio"
	"context"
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
	inboxTool(server, &mcp.Tool{Name: "board", Description: "Read claims, reservations, open needs, answers and notes for project and workspace_id. Set watch to a scope for inbox updates, . for all or empty to stop."},
		func(_ context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
			view, err := box.Board(in.InboxAddress, in.Watch)
			return nil, view, err
		})
}

const boardUsage = "use manager board ACTOR PROJECT WORKSPACE_ID [needs | need SCOPE | answer ID | resolve ID] [--json]"

func (o options) board() error {
	if len(o.args) < 3 || len(o.args) > 5 || len(o.args) == 4 && o.args[3] != "needs" {
		return errors.New(boardUsage)
	}
	address, err := runtime.BoardAddress(o.args[1], o.args[2])
	if err != nil {
		return err
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	box, err := openBoard(p, o.args[0])
	if err != nil {
		return err
	}
	if len(o.args) == 5 {
		return o.postNeed(box.Inbox, address)
	}
	view, err := box.Board(address, nil)
	if err != nil {
		return err
	}
	if len(o.args) == 4 {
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
	if len(view.Claims)+len(view.Notes)+len(view.Needs) == 0 {
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SCOPE\tAUTHOR\tWORK\tNEED ID\tPROCESS\tUTC\tNOTE")
	printMark := func(m board.Mark) {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Scope, m.Actor, m.Kind, m.NeedID, m.ProcessID, m.At.UTC().Format(time.DateTime), m.Text)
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

func (o options) postNeed(box *runtime.Inbox, address runtime.InboxAddress) error {
	action, target := o.args[3], o.args[4]
	var scope string
	var in board.Input
	switch action {
	case "need", "answer":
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
		if action == "need" {
			scope = target
			in.Need = &text
		} else {
			in.Answer = &board.Answer{ID: target, Text: text}
		}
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
