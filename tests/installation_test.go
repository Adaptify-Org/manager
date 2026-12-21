package tests

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"manager/internal/testenv"
)

// A downloaded archive contains a runnable team and all required notices.
// The installed executable must work outside the repository with no Go
// toolchain, no source files and no inherited developer environment.
// Verifies: F1.6.
func TestStandaloneInstallation(t *testing.T) {
	dist := t.TempDir()
	build := exec.Command("sh", "packaging/release/package.sh", dist)
	build.Dir = ".."
	build.Env = append(os.Environ(), "VERSION=v0.1.0-test", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("package: %v %s", err, out)
	}
	name := "manager-v0.1.0-test-" + runtime.GOOS + "-" + runtime.GOARCH
	archive := filepath.Join(dist, name+".tar.gz")
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(archive + ".sha256")
	if err != nil || strings.TrimSpace(string(sum)) != fmt.Sprintf("%x  %s", sha256.Sum256(data), filepath.Base(archive)) {
		t.Fatalf("invalid checksum: %q %v", sum, err)
	}
	if out, err := exec.Command("tar", "-xzf", archive, "-C", dist).CombinedOutput(); err != nil {
		t.Fatalf("extract: %v %s", err, out)
	}
	base := filepath.Join(dist, name)
	for _, file := range []string{"LICENSE", "THIRD_PARTY_NOTICES", "INSTALL.md"} {
		if info, err := os.Stat(filepath.Join(base, file)); err != nil || info.Size() == 0 {
			t.Fatalf("missing %s: %v", file, err)
		}
	}

	// Keep the socket path short on macOS, even if the archive lives deep
	// inside the build directory.
	root, err := os.MkdirTemp(testenv.Temp(), "mgr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	s := sandbox{t, filepath.Join(root, "manager"), filepath.Join(root, "state"), filepath.Join(base, "examples", "team"), ""}
	if out, err := exec.Command("install", "-m", "755", filepath.Join(base, "manager"), s.exe).CombinedOutput(); err != nil {
		t.Fatalf("install: %v %s", err, out)
	}
	if got := s.run("--version"); got != "manager v0.1.0-test" {
		t.Fatal(got)
	}
	contains(t, s.run("plan"), "alice-dev", "bob-review")
	if _, err := os.Stat(s.home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("version or plan touched state: %v", err)
	}
	t.Cleanup(func() {
		if out, err := s.command(context.Background(), "down").CombinedOutput(); err != nil {
			t.Errorf("cleanup: %v %s", err, out)
		}
	})
	s.run("up")
	contains(t, s.run("ps"), "2 running", "alice-dev", "bob-review")
	contains(t, s.run("ps", "-a"), "3 registered, 2 running, 1 idle")
	contains(t, s.run("down"), "2 stopped")
	contains(t, s.run("ps"), "3 registered, 0 running, 3 idle", "alice-dev", "alice-review", "bob-review")
	contains(t, s.run("ps", "--all"), "3 registered, 0 running, 3 idle")
	providers := s
	providers.dir = filepath.Join(base, "examples", "providers")
	contains(t, providers.run("check"), "3 actors, 0 starts")
	if _, err := os.Stat(filepath.Join(providers.dir, "connections.example.yaml")); err != nil {
		t.Fatal(err)
	}
	tasks := s
	tasks.dir = filepath.Join(base, "examples", "tasks")
	contains(t, tasks.run("check"), "1 actors, 0 starts")
	for _, file := range []string{"connections.example.yaml", "request.json"} {
		if _, err := os.Stat(filepath.Join(tasks.dir, file)); err != nil {
			t.Fatal(err)
		}
	}
}
