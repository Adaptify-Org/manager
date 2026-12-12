package tests

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A copied snapshot has no live lease. It must not be repaired or labelled
// by discovery. One unreadable project must not conceal a healthy one.
// Verifies: F2.7.
func TestStatusDiscovery(t *testing.T) {
	s := newSandbox(t)
	id := strings.Fields(s.run("up", "alice-dev"))[1]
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
	if err := os.Symlink(dir, filepath.Join(s.home, "p-2222222222222222")); err != nil {
		t.Fatal(err)
	}
	if got := s.run("ps", "-q"); got != id {
		t.Fatal(got)
	}
	contains(t, s.run("ps", "-a"), filepath.Base(stale), "6 registered, 1 running, 5 idle")
	if after, err := os.ReadFile(path); err != nil || string(after) != string(data) {
		t.Fatalf("ps repaired a stale snapshot: %v", err)
	}
	label := filepath.Join(stale, "project.name")
	if _, err := os.Stat(label); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ps cached a label: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "project.name"), label); err != nil {
		t.Fatal(err)
	}
	contains(t, s.run("ps", "-a"), filepath.Base(stale))
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := s.command(t.Context(), "ps", "-q").Output()
	if err == nil || strings.TrimSpace(string(out)) != id {
		t.Fatalf("missing partial list or error: %s %v", out, err)
	}
}

// A project archive changes only the global agent list. An explicit
// project, usage and history remain available and a new run resurfaces it.
// Verifies: F2.7, F2.12.
func TestProjectArchive(t *testing.T) {
	s := newSandbox(t)
	s.run("up", "alice-dev")
	if s.command(t.Context(), "archive", "team").Run() == nil {
		t.Fatal("archived a running worker")
	}
	s.run("down")
	contains(t, s.run("ps"), "(directory)", "LAST START", "RUNS", "stopped", "never")
	contains(t, s.run("ps", "--details"), "IDENTITY", "ROLE", "reviewer")
	dir := filepath.Dir(s.run("connection", "path"))
	path := filepath.Join(dir, "registry.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, s.run("archive", "team"), "archived team", "3 agents")
	contains(t, s.run("ps"), "0 registered", "3 archived agents hidden")
	contains(t, s.run("ps", "--json"), `"actors": []`)
	contains(t, s.run("ps", "-a"), "team", "[archived]", "stopped")
	contains(t, s.run("compose", "ps", "--json"), `"archived": true`, `"runs": 1`)
	contains(t, s.run("history", "alice-dev"), "stopped")
	contains(t, s.run("restore", "team"), "restored team")
	contains(t, s.run("ps"), "3 registered", "alice-dev")
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("archive changed registry data")
	}
	s.run("archive", filepath.Base(dir))
	s.run("up", "alice-dev")
	contains(t, s.run("ps"), "3 registered, 1 running")
	s.run("down")
	contains(t, s.run("ps"), "3 registered, 0 running")
	s.run("-p", "team", "compose", "apply")
	if out, err := s.command(t.Context(), "archive", "team").CombinedOutput(); err == nil || !strings.Contains(string(out), "ambiguous") {
		t.Fatal("ambiguous project", string(out), err)
	}
	s.run("archive", filepath.Base(dir))
	contains(t, s.run("ps"), "(named)", "3 registered")
	contains(t, s.run("ps", "-a"), "(directory)", "(named)", "6 registered")
	for _, target := range []string{"Team", "../team", "*"} {
		if s.command(t.Context(), "archive", target).Run() == nil {
			t.Fatal("accepted inexact target", target)
		}
	}
}
