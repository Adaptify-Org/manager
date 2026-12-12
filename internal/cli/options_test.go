package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Prefer the selected Manager home. Keep an existing Agent Runtime
// registry reachable until the operator explicitly switches directories.
// Verifies: F1.5.
func TestManagerHome(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("MANAGER_HOME", "")
	t.Setenv("AGENT_RUNTIME_HOME", "")
	current := filepath.Join(base, ".manager")
	old := filepath.Join(base, ".agent-runtime")
	expect := func(want string) {
		t.Helper()
		if got, err := managerHome(); err != nil || got != want {
			t.Fatalf("home = %q, %v, want %q", got, err, want)
		}
	}
	create := func(dir string) {
		t.Helper()
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	expect(current)
	create(old)
	expect(old)
	create(current)
	expect(current)
	t.Setenv("AGENT_RUNTIME_HOME", "custom-old")
	expect("custom-old")
	t.Setenv("MANAGER_HOME", "custom-new")
	expect("custom-new")
}
