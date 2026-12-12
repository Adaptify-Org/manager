package tests

import (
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
