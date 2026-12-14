package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/internal/board"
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
	inboxTool(server, &mcp.Tool{Name: "board", Description: "Read claims and notes for project and workspace_id. Set watch to a scope for inbox updates, . for all or empty to stop."},
		func(_ context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
			view, err := box.Board(in.InboxAddress, in.Watch)
			return nil, view, err
		})
}

func (o options) board() error {
	if len(o.args) != 3 {
		return errors.New("use manager board ACTOR PROJECT WORKSPACE_ID [--json]")
	}
	address, err := runtime.BoardAddress(o.args[1], o.args[2])
	if err != nil {
		return err
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	r, err := runtime.Read(p.Dir)
	if err != nil {
		return err
	}
	h, err := open(p)
	if err != nil {
		return err
	}
	box := h.OpenInbox(&r, o.args[0])
	if !box.SupportsBoard() {
		return errors.New("board unavailable for this Actor")
	}
	view, err := box.Board(address, nil)
	if err != nil {
		return err
	}
	if o.json {
		return output(view)
	}
	fmt.Printf("%s  %d active claims  %d recent notes\n", address.Project, len(view.Claims), len(view.Notes))
	if view.Watching != "" {
		fmt.Printf("%s watches %s\n", o.args[0], view.Watching)
	}
	if len(view.Claims)+len(view.Notes) == 0 {
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SCOPE\tACTOR\tWORK\tPROCESS\tUTC\tNOTE")
	printMark := func(m board.Mark) {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", m.Scope, m.Actor, m.Kind, m.ProcessID, m.At.UTC().Format(time.DateTime), m.Text)
	}
	for _, m := range view.Claims {
		printMark(m)
	}
	for i := len(view.Notes) - 1; i >= 0; i-- {
		printMark(view.Notes[i])
	}
	return w.Flush()
}
