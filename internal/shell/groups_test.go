package shell

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// leader starts a process that leads a group of its own until the test
// ends, as a listed command's leader does.
func leader(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

// started is the start time the system reports for process pid.
func started(t *testing.T, pid int) string {
	t.Helper()
	start, _, ok := process(pid)
	if !ok {
		t.Fatal("no process", pid)
	}
	return start
}

// listing is what Manager lists for process pid in this boot.
func listing(t *testing.T, pid int) string {
	t.Helper()
	id, ok := boot()
	if !ok {
		t.Fatal("no boot identity")
	}
	return id + " " + started(t, pid)
}

// thisBoot is an entry of this boot with start time start.
func thisBoot(t *testing.T, start string) string {
	t.Helper()
	id, ok := boot()
	if !ok {
		t.Fatal("no boot identity")
	}
	return id + " " + start
}

// running reports whether cmd's process has not ended.
func running(cmd *exec.Cmd) bool {
	_, ended, ok := process(cmd.Process.Pid)
	return ok && !ended
}

// listEntry writes content at dir's entry for prefix and pid with mode.
func listEntry(t *testing.T, dir, prefix string, pid int, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, prefix+strconv.Itoa(pid))
	if err := os.WriteFile(path, []byte(content), mode); err != nil || os.Chmod(path, mode) != nil {
		t.Fatal(path, err)
	}
	return path
}

// A listed group gets SIGKILL only while its leader is still the process
// its entry names by start time. An entry whose id now names another
// process, as when a tool server died mid-command and the id passed on,
// is taken off and kills nothing, as is an entry that is not a private
// regular file. A folder that is a link, or that others may enter, is
// left as it is.
// Verifies: S1.13.1.
func TestListedGroups(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "groups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stale, open, linked, listed := leader(t), leader(t), leader(t), leader(t)
	// 1970's first second: a start time stale's process does not have.
	listEntry(t, dir, "group-", stale.Process.Pid, thisBoot(t, "1.000000"), 0600)
	listEntry(t, dir, "group-", open.Process.Pid, listing(t, open.Process.Pid), 0644)
	target := listEntry(t, t.TempDir(), "group-", linked.Process.Pid, listing(t, linked.Process.Pid), 0600)
	if err := os.Symlink(target, filepath.Join(dir, "group-"+strconv.Itoa(linked.Process.Pid))); err != nil {
		t.Fatal(err)
	}
	listEntry(t, dir, "group-", listed.Process.Pid, listing(t, listed.Process.Pid), 0600)
	if n := EndListed(dir); n != 1 {
		t.Fatal("groups killed", n)
	}
	var exit *exec.ExitError
	if err := listed.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("the listed group was not killed", err)
	}
	for _, cmd := range []*exec.Cmd{stale, open, linked} {
		if !running(cmd) {
			t.Fatal("killed a group its entry did not identify", cmd.Process.Pid)
		}
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the folder stayed", err)
	}

	// A folder that is a link, or that others may enter, kills nothing.
	kept := leader(t)
	real := filepath.Join(t.TempDir(), "real")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	listEntry(t, real, "group-", kept.Process.Pid, listing(t, kept.Process.Pid), 0600)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if n := EndListed(link); n != 0 {
		t.Fatal("a linked folder killed", n)
	}
	if err := os.Chmod(real, 0755); err != nil {
		t.Fatal(err)
	}
	if n := EndListed(real); n != 0 {
		t.Fatal("an open folder killed", n)
	}
	if servers, groups, _ := KillListed(real); servers != 0 || groups != 0 || !running(kept) {
		t.Fatal("an open folder killed", servers, groups)
	}

	// A server entry that is locked, but whose id is now another process's,
	// kills nothing.
	if err := os.Chmod(real, 0700); err != nil {
		t.Fatal(err)
	}
	other := leader(t)
	path := listEntry(t, real, "server-", other.Process.Pid, thisBoot(t, "1.000000"), 0600)
	held, err := os.Open(path)
	if err != nil || syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		t.Fatal("lock", err)
	}
	defer held.Close()
	if err := os.Remove(filepath.Join(real, "group-"+strconv.Itoa(kept.Process.Pid))); err != nil {
		t.Fatal(err)
	}
	if servers, groups, still := KillListed(real); servers != 0 || groups != 0 || still != 1 || !running(other) {
		t.Fatal("a stale server entry", servers, groups, still)
	}
}

// An entry written in another boot of the machine, or one that names no
// boot, as an earlier Manager wrote them, names no process even with the
// id and start time of one that runs now: Linux counts a start time from
// each boot, so a process of a later boot can match a stale entry. Such an
// entry is taken off and kills nothing, for recovery's EndListed as for
// KillListed, and an entry of this boot still ends its group.
// Verifies: S1.13.1.
func TestListedOtherBoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "groups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other, none, same := leader(t), leader(t), leader(t)
	listEntry(t, dir, "group-", other.Process.Pid, "another-boot "+started(t, other.Process.Pid), 0600)
	listEntry(t, dir, "group-", none.Process.Pid, started(t, none.Process.Pid), 0600)
	listEntry(t, dir, "group-", same.Process.Pid, listing(t, same.Process.Pid), 0600)
	if n := EndListed(dir); n != 1 {
		t.Fatal("groups killed", n)
	}
	var exit *exec.ExitError
	if err := same.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("the group of this boot was not killed", err)
	}
	if !running(other) || !running(none) {
		t.Fatal("killed a group listed in another boot or in none")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the folder stayed", err)
	}

	// A locked server entry from another boot, or naming none, gets no
	// signal either, nor does a group listed beside it.
	for _, form := range []string{"another-boot " + started(t, other.Process.Pid), started(t, other.Process.Pid)} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := listEntry(t, dir, "server-", other.Process.Pid, form, 0600)
		held, err := os.Open(path)
		if err != nil || syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			t.Fatal("lock", err)
		}
		listEntry(t, dir, "group-", none.Process.Pid, "another-boot "+started(t, none.Process.Pid), 0600)
		servers, groups, still := KillListed(dir)
		held.Close()
		if servers != 0 || groups != 0 || still != 1 || !running(other) || !running(none) {
			t.Fatal("an entry from another boot", form, servers, groups, still)
		}
		EndListed(dir)
	}
}

// A command's group is listed with the boot and its leader's start time,
// and stays listed after the leader ends, until the wait, which kills what
// is left of the group and takes the entry off.
// Verifies: S1.13.1.
func TestListedUntilReaped(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "groups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := &Session{groups: dir}
	cmd := inGroup(exec.CommandContext(t.Context(), "/bin/sh", "-s"))
	wait, err := s.launch(cmd, "sleep 60 &\necho $! >"+filepath.Join(dir, "child")+"\nexit 3\n")
	if err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	path := filepath.Join(dir, "group-"+strconv.Itoa(pgid))
	f, got, ok := openEntry(path)
	if !ok || got != listing(t, pgid) {
		t.Fatal("not listed with the boot and its start time", got)
	}
	f.Close()
	// The leader has ended, but nothing has reaped it, so its entry still
	// names it.
	for _, ended, _ := process(pgid); !ended; _, ended, _ = process(pgid) {
		time.Sleep(exitPoll)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("unlisted before the wait", err)
	}
	var exit *exec.ExitError
	if err := wait(); !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("still listed", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "child"))
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(child, 0) == nil; time.Sleep(exitPoll) {
		if time.Now().After(deadline) {
			t.Fatal("the group's child outlived the command")
		}
	}
}

// No signal of Manager's reaches an id of 1 or below, Manager's own
// process or group, or its session leader's; a group it started gets one.
// Verifies: S1.13.1.
func TestSpared(t *testing.T) {
	sid, err := unix.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{-1, 0, 1, os.Getpid(), syscall.Getpgrp(), sid} {
		// Signal 0 only asks, so a wrong answer here signals nothing.
		if err := KillGroup(id, 0); err != errSpared {
			t.Fatal("not spared", id, err)
		}
	}
	if err := KillGroup(leader(t).Process.Pid, 0); err != nil {
		t.Fatal(err)
	}
}

// A server entry that names an id KillGroup spares, here the test's own
// process, gets no signal from KillListed, even while it is locked and its
// start time is that process's own: the server reads as still running.
// Verifies: S1.13.1.
func TestListedServerSpared(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "groups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := listEntry(t, dir, "server-", os.Getpid(), listing(t, os.Getpid()), 0600)
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if servers, groups, running := KillListed(dir); servers != 0 || groups != 0 || running != 1 {
		t.Fatal(servers, groups, running)
	}
}

// On Linux a process's start time and state come from its line in
// /proc/PID/stat, counted from the last parenthesis: the command's name
// may hold spaces and parentheses, even ones that look like fields.
// Verifies: S1.13.1.
func TestProcStat(t *testing.T) {
	// Fields 4 to 24, with 98765 as the start time, field 22.
	const rest = " 1 4242 4242 0 -1 4194560 120 0 0 0 1 0 0 0 20 0 1 0 98765 8392704 200"
	for _, tc := range []struct {
		line, start string
		ended, ok   bool
	}{
		{"4242 (sleep) S" + rest + "\n", "98765", false, true},
		{"4242 (my (odd) name) R" + rest, "98765", false, true},
		{"4242 (x) Z 1 2) S" + rest, "98765", false, true},
		{"4242 (a b) Z" + rest, "98765", true, true},
		{"4242 (gone) X" + rest, "98765", true, true},
		{"4242 (short) S 1 4242 4242", "", false, false},
		{"4242 sleep S" + rest, "", false, false},
		{"", "", false, false},
	} {
		if start, ended, ok := procStat([]byte(tc.line)); start != tc.start || ended != tc.ended || ok != tc.ok {
			t.Errorf("%q: got %q %v %v", tc.line, start, ended, ok)
		}
	}
}
