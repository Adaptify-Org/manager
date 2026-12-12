package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/daemon"
	"manager/runtime"
)

// Start twice, add a stale project after startup and watch the daemon
// persist its exit without a foreground registry command. Stopping the
// daemon leaves the original worker and its lease alone.
// Verifies: F1.3, F2.11.
func TestDaemonLifecycle(t *testing.T) {
	s := newSandbox(t)
	contains(t, s.run("daemon"), "daemon stopped")
	if _, err := os.Stat(s.home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status created a home: %v", err)
	}
	for _, args := range [][]string{{"-p", "other", "daemon", "start"}, {"daemon", "stop", "-f", "other"}, {"daemon", "restart"}} {
		if s.command(t.Context(), args...).Run() == nil {
			t.Fatal("accepted", args)
		}
	}
	id := strings.Fields(s.run("up", "alice-dev"))[1]
	run := func(action string) daemon.Status {
		t.Helper()
		var status daemon.Status
		if err := json.Unmarshal([]byte(s.run("daemon", action, "--json")), &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	t.Cleanup(func() { s.command(context.Background(), "daemon", "stop").Run() })
	started := run("start")
	if started.State != "running" || started.PID == 0 || started.Projects != 1 || started.Problems != 0 || started != run("start") {
		t.Fatal(started)
	}
	for _, name := range []string{"daemon.lock", "daemon.sock"} {
		info, err := os.Stat(filepath.Join(s.home, name))
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal(name, info, err)
		}
	}
	dir := filepath.Dir(s.run("connection", "path"))
	data, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(s.home, "p-1111111111111111")
	if err := os.Mkdir(stale, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(stale, "registry.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(path)
		var r runtime.Registry
		if err != nil || json.Unmarshal(data, &r) != nil || len(r.Processes) != 1 || r.Processes[0].ID != id {
			t.Fatal("unexpected recovery", err)
		}
		if r.Processes[0].Status == "exited" && r.Processes[0].Ended != nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("daemon never persisted the exit")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if status := run("status"); status.PID != started.PID || status.Projects != 2 || status.Problems != 0 {
		t.Fatal(status)
	}
	if run("stop").State != "stopped" || run("stop").State != "stopped" {
		t.Fatal("daemon did not stop")
	}
	if got := s.run("ps", "-q"); got != id {
		t.Fatal("lost worker", got)
	}
	contains(t, s.run("ps"), "6 registered, 1 running, 5 idle")
	contains(t, s.run("daemon", "start"), "daemon running")
	contains(t, s.run("daemon", "stop"), "daemon stopped")
	s.checkPrivate()
}

// A misplaced file must never be treated as a stale control socket.
// Verifies: F2.11.
func TestDaemonRefusesUnsafeHome(t *testing.T) {
	s := newSandbox(t)
	if err := os.Mkdir(s.home, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.home, "daemon.sock")
	write(t, path, "preserve")
	if s.command(t.Context(), "daemon", "start").Run() == nil {
		t.Fatal("accepted a regular file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "preserve" {
		t.Fatal("replaced a regular file")
	}
	if err := os.Chmod(s.home, 0755); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(s.home, 0700)
	if s.command(t.Context(), "daemon", "status").Run() == nil {
		t.Fatal("accepted public home")
	}
}
