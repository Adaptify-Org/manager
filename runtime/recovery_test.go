package runtime

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/shell"
	"manager/internal/testenv"
)

// A worker that owns a lease but has no socket may still be starting.
// Only a released lease proves that it is safe to retire the reservation.
// Read-only previews must observe the exit without persisting recovery.
// Verifies: F1.3, F2.3.
func TestRecovery(t *testing.T) {
	home, err := os.MkdirTemp(testenv.Temp(), "ar-")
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

// A reply that recovery finds abandoned after the Manager that ran it
// ended without its cleanup, as on a crash, ends exited without the
// record of its sender's end, so its partial usage stays a gap in the
// daily budget. Recovery also ends what the run left listed: a group
// whose leader is still the process its entry names by boot and start
// time gets SIGKILL, a group listed in another boot or with no boot is
// spared, and the folder goes.
// Verifies: F1.11, F1.14, S1.13.1.
func TestRecoverAbandonedReply(t *testing.T) {
	home, err := os.MkdirTemp(testenv.Temp(), "ar-")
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
	a := c.Actors[name]
	a.Agent.Driver = "docker-agent"
	p := Process{ID: rand.Text(), Actor: name, Definition: a, Started: time.Now(), Status: "running", RequestID: "message-1",
		From: "lead", ParentID: rand.Text(), Usage: &driver.Usage{Partial: true, Tokens: &driver.Tokens{Input: 1, Output: 1}}, Revision: 1}
	if err := h.save(&Registry{Team: c.Team, Revision: 1, Processes: []Process{p}}); err != nil {
		t.Fatal(err)
	}
	dir := h.groupsPath(p.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	left := exec.Command("/bin/sleep", "600")
	left.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := left.Start(); err != nil {
		t.Fatal(err)
	}
	defer left.Process.Kill()
	ended := make(chan struct{})
	go func() {
		left.Wait()
		close(ended)
	}()
	if _, err := shell.ListGroup(dir, left.Process.Pid); err != nil {
		t.Fatal(err)
	}
	// Two more groups, listed as by another boot and as by a Manager that
	// recorded no boot, which recovery must spare.
	var spared []chan struct{}
	for _, other := range []string{"another-boot ", ""} {
		kept := exec.Command("/bin/sleep", "600")
		kept.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := kept.Start(); err != nil {
			t.Fatal(err)
		}
		defer kept.Process.Kill()
		done := make(chan struct{})
		go func() {
			kept.Wait()
			close(done)
		}()
		spared = append(spared, done)
		if _, err := shell.ListGroup(dir, kept.Process.Pid); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "group-"+strconv.Itoa(kept.Process.Pid))
		data, err := os.ReadFile(path)
		_, start, ok := strings.Cut(string(data), " ")
		if err != nil || !ok || os.WriteFile(path, []byte(other+start), 0600) != nil {
			t.Fatal("entry", string(data), err)
		}
	}
	r, err := h.Snapshot()
	if err != nil || r.Processes[0].Status != "exited" || r.Processes[0].EndedBySender {
		t.Fatalf("%+v %v", r.Processes, err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery left the listed group running")
	}
	time.Sleep(100 * time.Millisecond)
	for _, done := range spared {
		select {
		case <-done:
			t.Fatal("recovery killed a group listed in another boot or in none")
		default:
		}
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("recovery left the folder of groups:", err)
	}
	tokens := int64(50)
	r.Actors[name] = agent.Actor{Agent: a.Agent, Limits: &agent.Limits{Tokens: &tokens}}
	if got := r.limit(name, time.Now()); got != "tokens_unavailable" {
		t.Fatal("a recovered reply counted as measured:", got)
	}
}
