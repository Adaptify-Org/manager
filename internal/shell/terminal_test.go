package shell

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Verify network selection without making network connections.
// Verifies: S1.19.2.
func TestTerminalNetwork(t *testing.T) {
	for _, mode := range []string{"none", "bridge"} {
		config := Terminal{Workspace: strings.Repeat("a", 64), Network: mode == "bridge"}
		s := Session{config: Config{Terminal: config}}
		args, err := s.dockerAccess()
		if !config.Valid() || err != nil || !slices.Contains(args, "--network="+mode) || slices.Contains(args, "--mount") {
			t.Fatal("wrong network or unexpected bind", args, err)
		}
	}
}

// Verifies: S1.19.2.
func TestTerminalMemory(t *testing.T) {
	for _, limit := range []string{"256m", "512m", "1g", "2g", "4g"} {
		s := Session{config: Config{Terminal: Terminal{Workspace: strings.Repeat("a", 64), Memory: limit}}}
		args, err := s.dockerAccess()
		if err != nil || !slices.Contains(args, "--memory="+limit) || !slices.Contains(args, "--memory-swap="+limit) ||
			slices.Contains(args, "XDG_CACHE_HOME=/tmp/cache") != (limit != "256m") {
			t.Fatal("wrong resource limits", args, err)
		}
	}
	if (Terminal{Workspace: strings.Repeat("a", 64), Memory: "unlimited"}).Valid() {
		t.Fatal("accepted an unbounded terminal")
	}
}

// The container keeps one CPU, 64 processes and 64 MiB of /work unless a
// grant sets more, up to the host's own CPUs. A grant cannot remove a
// bound: zero keeps the default and a negative or malformed value fails.
// Verifies: S1.19.2.
func TestTerminalLimits(t *testing.T) {
	key := strings.Repeat("a", 64)
	limits := func(config Terminal) []string {
		t.Helper()
		args, err := (&Session{config: Config{Terminal: config}}).dockerAccess()
		if !config.Valid() || err != nil {
			t.Fatal(config, err)
		}
		return args
	}
	args := limits(Terminal{Workspace: key})
	if !slices.Contains(args, "--cpus=1") || !slices.Contains(args, "--pids-limit=64") || !strings.Contains(strings.Join(args, " "), "/work:rw,exec,nosuid,nodev,size=64m,") {
		t.Fatal("wrong defaults", args)
	}
	args = limits(Terminal{Workspace: key, CPUs: goruntime.NumCPU(), Processes: 512, Work: "1g"})
	if !slices.Contains(args, "--cpus="+strconv.Itoa(goruntime.NumCPU())) || !slices.Contains(args, "--pids-limit=512") || !strings.Contains(strings.Join(args, " "), "/work:rw,exec,nosuid,nodev,size=1g,") {
		t.Fatal("grant not applied", args)
	}
	for _, bad := range []Terminal{{CPUs: -1}, {CPUs: goruntime.NumCPU() + 1}, {Processes: -1}, {Work: "0m"}, {Work: "64"}, {Work: "1t"}, {Work: "64m,uid=0"}} {
		bad.Workspace = key
		if _, err := (&Session{config: Config{Terminal: bad}}).dockerAccess(); bad.Valid() || err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// Only a standalone working branch with ordinary metadata can be granted.
// Verifies: S1.19.2, S1.19.3.
func TestTerminalBranches(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := filepath.Join(dir, ".git")
	if err := os.Mkdir(git, 0700); err != nil {
		t.Fatal(err)
	}
	profile := Terminal{Root: dir, Workspace: strings.Repeat("a", 64)}
	// A HEAD longer than the granted branch's line is not read.
	profile.Branch = "feature/test"
	if os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/feature/test\n\n"), 0600) != nil || profile.Valid() {
		t.Fatal("read a HEAD past the branch's line")
	}
	// A branch name has no length of Manager's own.
	long := "feature/" + strings.Repeat("x", 240)
	for _, branch := range []string{"main", "master", "MaIn", "../outside", "-x", long, "feature/test"} {
		profile.Branch = branch
		if err := os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/"+branch+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if profile.Valid() != ((branch == "feature/test" || branch == long) && os.Geteuid() != 0) {
			t.Fatal("unexpected branch result", branch)
		}
	}
	extra := Attachment{Root: dir, Branch: "feature/test"}
	if extra.Valid(profile) {
		t.Fatal("a checkout cannot mount itself")
	}
	profile.Workspace = strings.Repeat("A", 64)
	if profile.Valid() {
		t.Fatal("invalid instance")
	}
	profile.Workspace = strings.Repeat("a", 64)
	profile.Root = filepath.Join(t.TempDir(), "alias")
	if os.Symlink(dir, profile.Root) != nil || profile.Valid() {
		t.Fatal("linked checkout")
	}
}
