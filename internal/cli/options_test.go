package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// A sampling option must never turn a one-shot command into a watch.
// Verifies: F2.17.
func TestSamplingFlags(t *testing.T) {
	for _, args := range [][]string{
		{"stats", "--interval", "1s"}, {"stats", "--count", "2"},
		{"stats", "--live", "--count", "0"}, {"stats", "--live", "--interval", "99ms"},
		{"stats", "--live", "--interval", "bad"}, {"ps", "--live"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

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

// A per-project directory must not bypass the home ownership check.
// Verifies: F2.2.
func TestProjectRequiresPrivateHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MANAGER_HOME", home)
	if err := os.Chmod(home, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := (options{file: "compose.yaml"}).project(); err == nil {
		t.Fatal("accepted a shared state directory")
	}
}

// Project and file flags work around the up verb and target list.
// Follow uses its own short flag and text payloads cannot select a project.
// Verifies: F2.1, F2.2, F2.6, F2.7.
func TestCommandOptions(t *testing.T) {
	for _, args := range [][]string{
		{"-p", "team", "-f", "alt.yml", "up", "alice"},
		{"up", "alice", "-f", "alt.yml", "--project", "team"},
		{"up", "-p", "team", "alt.yml", "alice"},
	} {
		o, err := parse(args)
		if err != nil || o.file != "alt.yml" || o.name != "team" || o.action != "up" || len(o.args) != 1 || o.args[0] != "alice" {
			t.Fatalf("%v: %+v %v", args, o, err)
		}
	}
	o, err := parse([]string{"-f", "alt.yml", "logs", "bob", "-f"})
	if err != nil || !o.follow || o.file != "alt.yml" || len(o.args) != 1 {
		t.Fatalf("logs: %+v %v", o, err)
	}
	o, err = parse([]string{"send", "bob", "-p", "private", "--legacy"})
	if err != nil || o.name != "" || o.legacy || len(o.args) != 4 {
		t.Fatalf("payload: %+v %v", o, err)
	}
	for _, args := range [][]string{{"down", "-p", ""}, {"-f", "", "down"}, {"down", "--legacy", "-p", "other"}} {
		if _, err := parse(args); err == nil {
			t.Fatalf("accepted ambiguous project %v", args)
		}
	}
	for _, args := range [][]string{
		{"ps", "extra"}, {"ps", "-q", "--json"}, {"ps", "--filter", "role="},
		{"ps", "--filter", "bad=field"}, {"ps", "--filter", "status=unknown"}, {"down", "-a"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatalf("accepted invalid flags %v", args)
		}
	}
}
