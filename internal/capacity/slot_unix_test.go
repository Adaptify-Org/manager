//go:build linux || darwin

package capacity

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const helperEnv = "CAPACITY_TEST_HELPER_HOME"

func privateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestSlotExclusiveAndRelease(t *testing.T) {
	home := privateHome(t)
	r1, reason := acquireSlot(home, 1)
	if r1 == nil {
		t.Fatalf("first acquire: %q", reason)
	}
	if r2, reason := acquireSlot(home, 1); r2 != nil || reason != "capacity: all slots busy" {
		t.Fatalf("second acquire: got %v %q", r2 != nil, reason)
	}
	r1()
	r1() // repeat release is safe
	r3, reason := acquireSlot(home, 1)
	if r3 == nil {
		t.Fatalf("reacquire: %q", reason)
	}
	r3()
}

func TestSlotLimitTwo(t *testing.T) {
	home := privateHome(t)
	a, _ := acquireSlot(home, 2)
	b, _ := acquireSlot(home, 2)
	if a == nil || b == nil {
		t.Fatal("expected two slots")
	}
	defer a()
	defer b()
	if c, reason := acquireSlot(home, 2); c != nil || reason != "capacity: all slots busy" {
		t.Fatalf("third: got %v %q", c != nil, reason)
	}
}

func TestSlotRejects(t *testing.T) {
	missing := filepath.Join(privateHome(t), "missing")
	if r, reason := acquireSlot(missing, 1); r != nil || reason != "capacity: home unavailable" {
		t.Errorf("missing home: %v %q", r != nil, reason)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Error("home must not be created")
	}

	open := privateHome(t)
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if r, reason := acquireSlot(open, 1); r != nil || reason != "capacity: home not private" {
		t.Errorf("open home: %v %q", r != nil, reason)
	}

	link := privateHome(t)
	target := filepath.Join(privateHome(t), "target")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(link, ".cold-slot-0.lock")); err != nil {
		t.Fatal(err)
	}
	if r, _ := acquireSlot(link, 1); r != nil {
		t.Error("symlink slot accepted")
	}
	homeLink := filepath.Join(privateHome(t), "homelink")
	if err := os.Symlink(privateHome(t), homeLink); err != nil {
		t.Fatal(err)
	}
	if r, _ := acquireSlot(homeLink, 1); r != nil {
		t.Error("symlink home accepted")
	}

	dir := privateHome(t)
	if err := os.Mkdir(filepath.Join(dir, ".cold-slot-0.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if r, _ := acquireSlot(dir, 1); r != nil {
		t.Error("directory slot accepted")
	}

	wide := privateHome(t)
	if err := os.WriteFile(filepath.Join(wide, ".cold-slot-0.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(wide, ".cold-slot-0.lock"), 0o666); err != nil {
		t.Fatal(err)
	}
	if r, reason := acquireSlot(wide, 1); r != nil || reason != "capacity: slot invalid" {
		t.Errorf("wide slot: %v %q", r != nil, reason)
	}
}

// TestHelperProcess is the child side of TestCrossProcess.
func TestHelperProcess(t *testing.T) {
	home := os.Getenv(helperEnv)
	if home == "" {
		t.Skip("helper only")
	}
	r, _ := acquireSlot(home, 1)
	if r == nil {
		os.Exit(3)
	}
	r()
	os.Exit(0)
}

func TestCrossProcess(t *testing.T) {
	home := privateHome(t)
	child := func() int {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		cmd.Env = append(os.Environ(), helperEnv+"="+home)
		err := cmd.Run()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0
	}
	r, reason := acquireSlot(home, 1)
	if r == nil {
		t.Fatalf("acquire: %q", reason)
	}
	if code := child(); code != 3 {
		t.Fatalf("child while held: exit %d, want 3", code)
	}
	r()
	if code := child(); code != 0 {
		t.Fatalf("child after release: exit %d, want 0", code)
	}
}
