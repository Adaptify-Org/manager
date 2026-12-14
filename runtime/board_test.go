package runtime

import (
	"path/filepath"
	"slices"
	"testing"

	"manager/agent"
)

// Losing the lease retires the claim even when the owner could not write
// its final status. Re-reading the recovered board never repeats the trail.
// Verifies: S1.7.3.
func TestBoardRecovery(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	h, err := Open(home, filepath.Join(home, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := agent.Load("../examples/team/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r := Registry{Team: c.Team, Revision: 1}
	p := r.newProcess("alice-dev")
	p.RequestID, p.Status, p.InboxBinding = "job", "running", "approved"
	p.Access = agent.Access{Networks: []string{"team", "extra"}, MCP: map[string][]string{"manager": {"inbox", "board"}}}
	if slices.Contains(r.modelTools(&p), "board") || slices.Contains(p.managerTools(), "board") {
		t.Fatal("offered board without an address")
	}
	p.Project, p.WorkspaceScope = "demo", "scope"
	if !slices.Contains(p.managerTools(), "board") {
		t.Fatal("missing tool")
	}
	box := p.mailbox()
	slices.Reverse(p.Access.Networks)
	if box != p.mailbox() {
		t.Fatal("network order split a board")
	}
	if err := h.startBoard(&r, &p, "runtime"); err != nil {
		t.Fatal(err)
	}
	r.Processes = []Process{p}
	if err := h.save(&r); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		err = h.locked(func(current *Registry) error {
			state, err := h.loadBoard(current, box.board)
			if err != nil {
				return err
			}
			if len(state.Claims) != 0 || len(state.Notes) != 1 || state.Notes[0].Text != "exited" || state.Notes[0].ProcessID != p.ID {
				t.Fatal(state)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
