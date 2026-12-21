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

// A gate's folder that a Manager left when it ended before its cleanup
// goes on recovery only once its gate is known to be over: never while
// another Manager on the home holds the gate lock, whose gate may use any
// folder there; then once recovery has ended its listed group, or when
// it names no entry; and never while the entry it names still lists a
// group, as a running Manager's run does.
// Verifies: S1.21.2, S1.13.1.
func TestRecoverGateFolders(t *testing.T) {
	home, err := os.MkdirTemp("", "ag-")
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
	abandoned := func() Process {
		return Process{ID: rand.Text(), Actor: name, Definition: a, Started: time.Now(), Status: "running", Revision: 1}
	}
	first := abandoned()
	if err := h.save(&Registry{Team: c.Team, Revision: 1, Processes: []Process{first}}); err != nil {
		t.Fatal(err)
	}
	// A group listed by the abandoned run, and one listed by a run that
	// recovery does not end.
	group := func(dir string) (int, chan struct{}) {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sleep", "600")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		done := make(chan struct{})
		go func() {
			cmd.Wait()
			close(done)
		}()
		if _, err := shell.ListGroup(dir, cmd.Process.Pid); err != nil {
			t.Fatal(err)
		}
		return cmd.Process.Pid, done
	}
	ended, endedDone := group(h.groupsPath(first.ID))
	runs := filepath.Join(home, "running.groups")
	running, runningDone := group(runs)
	workspaces := filepath.Join(home, "workspaces")
	if err := os.Mkdir(workspaces, 0700); err != nil {
		t.Fatal(err)
	}
	folder := func(name, entry string) string {
		dir := filepath.Join(workspaces, ".gate-"+name)
		for _, sub := range []string{"repo", "home", "tmp"} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
				t.Fatal(err)
			}
		}
		// What a gate leaves that it cannot write, as Go's module cache.
		if err := os.WriteFile(filepath.Join(dir, "tmp", "left"), nil, 0600); err != nil || os.Chmod(filepath.Join(dir, "tmp"), 0500) != nil {
			t.Fatal(err)
		}
		if entry != "" {
			if err := os.WriteFile(filepath.Join(dir, "group"), []byte(entry), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	listed := folder("listed", filepath.Join(h.groupsPath(first.ID), "group-"+strconv.Itoa(ended)))
	unlisted := folder("unlisted", "")
	used := folder("used", filepath.Join(runs, "group-"+strconv.Itoa(running)))
	there := func(dir string) bool {
		_, err := os.Lstat(dir)
		return err == nil
	}
	// Another Manager's gate holds the lock: recovery ends the abandoned
	// run's group and removes no folder.
	lock, err := os.OpenFile(filepath.Join(workspaces, "gate.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		t.Fatal(err)
	}
	r, err := h.Snapshot()
	if err != nil || r.Processes[0].Status != "exited" {
		t.Fatalf("%+v %v", r.Processes, err)
	}
	select {
	case <-endedDone:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery left the listed group running")
	}
	if !there(listed) || !there(unlisted) || !there(used) {
		t.Fatal("recovery removed a gate folder while the gate lock was held")
	}
	lock.Close()
	// The next recovery, with the lock free and no Process left to end,
	// removes the folders whose gates are over and keeps the one whose
	// entry still lists a group.
	if r, err := h.Snapshot(); err != nil || len(r.Processes) != 1 || r.Processes[0].Status != "exited" {
		t.Fatalf("%+v %v", r.Processes, err)
	}
	if there(listed) || there(unlisted) {
		t.Fatal("recovery left a gate folder whose gate is over")
	}
	if !there(used) {
		t.Fatal("recovery removed a folder whose gate's group is still listed")
	}
	select {
	case <-runningDone:
		t.Fatal("recovery ended a group it did not list")
	default:
	}
}
