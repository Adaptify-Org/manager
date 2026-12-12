package runtime

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/agent"
)

// A worker that owns a lease but has no socket may still be starting.
// Only a released lease proves that it is safe to retire the reservation.
// Read-only previews must observe the exit without persisting recovery.
// Verifies: F1.3, F2.3.
func TestRecovery(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "ar-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	h, err := Open(home, filepath.Join(home, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := agent.Load("../examples/team/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const name = "alice-dev"
	p := Process{ID: rand.Text(), Actor: name, Status: "starting", Definition: c.Actors[name], Revision: 1}
	if err := h.save(&Registry{Team: c.Team, Revision: 1, Processes: []Process{p}}); err != nil {
		t.Fatal(err)
	}
	owner, err := h.lease(name)
	if err != nil || owner == nil {
		t.Fatalf("lease: %v", err)
	}
	defer owner.Close()
	if _, err := h.Start(name); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("duplicate reservation: %v", err)
	}
	r, err := h.Snapshot()
	if err != nil || len(r.Processes) != 1 || r.Live(name) == nil || r.Live(name).ID != p.ID {
		t.Fatalf("lost reservation: %+v %v", r, err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "registry.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	view, err := Read(home)
	if err != nil || view.Live(name) != nil || view.Processes[0].Status != "exited" {
		t.Fatalf("read-only view retained a dead worker: %+v %v", view, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("read-only view wrote recovery records: %v", err)
	}
	r, err = h.Snapshot()
	if err != nil || r.Live(name) != nil || r.Processes[0].Status != "exited" || r.Processes[0].Ended == nil {
		t.Fatalf("lost exit: %+v %v", r, err)
	}
}

// A damaged state file must never be treated as a fresh registry.
// Verifies: F1.2.
func TestRefuseDamagedState(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	h, err := Open(home, filepath.Join(home, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := agent.Load("../examples/team/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "registry.json")
	for _, body := range []string{"{", "null", "{}"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Apply(c, nil); err == nil {
			t.Fatal("overwrote incomplete registry")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != body {
			t.Fatalf("registry was changed: %q, %v", data, err)
		}
	}
}
