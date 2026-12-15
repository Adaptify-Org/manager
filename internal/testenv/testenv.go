// Package testenv decides, for Manager's tests only, where they make their
// short-lived folders and sockets and which parts of a test the place
// they run in refuses. No production code imports it.
package testenv

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// shortTemp is the longest temp folder path the tests take as their root.
// A Unix socket path holds 104 bytes on macOS and 108 on Linux, its
// sockaddr_un, one of them the closing NUL. The deepest socket the tests
// make lies 72 bytes under the root: a folder of a test's own, named with
// a prefix of at most 4 bytes such as mgr- and up to 10 digits of
// MkdirTemp's suffix (15 with its /), /state (6), a project's /p- and 16
// hex digits (19) and a Process's / with its 26 character ID and .sock
// (32), so 104 - 1 - 72 = 31 bytes are left for the root. A macOS user's
// own /var/folders/.../T/ is longer, so outside a sandbox the tests keep
// /tmp.
const shortTemp = 31

// Temp names the folder in which tests make their short-lived folders:
// the system's temp folder when its path is short enough for the tests'
// sockets under it, else /tmp. A development copy's private TMPDIR is a
// short link to a long folder, and there /tmp is read-only. A test keeps
// the short path wherever it makes a socket: resolved, it is long again.
func Temp() string {
	if dir := strings.TrimSuffix(os.TempDir(), "/"); len(dir) <= shortTemp && dir != "" {
		return dir
	}
	return "/tmp"
}

// maxSocket is the longest socket path bind accepts.
func maxSocket() int {
	if runtime.GOOS == "darwin" {
		return 103
	}
	return 107
}

// Listen listens on a Unix socket at path. A path too long for a socket,
// as a resolved one in a development copy is, gets a link to a socket in a
// short folder under Temp, so that a stat of path finds a socket.
func Listen(t testing.TB, path string) net.Listener {
	t.Helper()
	at := path
	if len(path) > maxSocket() {
		dir, err := os.MkdirTemp(Temp(), "mgr-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		at = filepath.Join(dir, "s")
	}
	listener, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	if at != path {
		if err := os.Symlink(at, path); err != nil {
			t.Fatal(err)
		}
	}
	return listener
}

var sandbox, terminal, controlling, name struct {
	once   sync.Once
	reason string
	err    error
}

// The probes below skip a test only for a refusal that this process's own
// sandbox makes. Only the nested-sandbox probe shows such a sandbox: the
// kernel refuses to apply a profile, with sandbox_apply's "Operation not
// permitted", only inside one. A pseudo terminal or /dev/tty refused
// with EPERM or an own uid the account cannot name skips only when that
// probe has shown the sandbox. Wherever a sandbox can be applied, or off
// macOS, those refusals fail the test with the original error, as does
// any error a probe does not expect.

// inSandbox applies the smallest macOS profile once and tells whether the
// kernel refused it because this process is already inside a sandbox.
// Any other failure is kept with its output and fails the test.
func inSandbox() (bool, error) {
	if runtime.GOOS != "darwin" {
		return false, nil
	}
	sandbox.once.Do(func() {
		out, err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").CombinedOutput()
		switch {
		case err == nil:
		case strings.Contains(string(out), "sandbox_apply: Operation not permitted"):
			sandbox.reason = "inside a sandbox, which refuses a nested one (sandbox_apply: Operation not permitted)"
		default:
			sandbox.err = fmt.Errorf("sandbox-exec probe: %w: %s", err, strings.TrimSpace(string(out)))
		}
	})
	return sandbox.reason != "", sandbox.err
}

// NeedSandbox skips t when this process cannot start a macOS sandbox
// because it runs inside one.
func NeedSandbox(t testing.TB) {
	t.Helper()
	inside, err := inSandbox()
	if err != nil {
		t.Fatal(err)
	}
	if inside {
		t.Skip("needs a nested sandbox: " + sandbox.reason)
	}
}

// refused skips t for a probe's refusal when the sandbox probe has shown
// a sandbox, and otherwise fails t with the refusal itself.
func refused(t testing.TB, what string, refusal error) {
	t.Helper()
	inside, err := inSandbox()
	if err != nil {
		t.Fatalf("%v (%s); %v", refusal, what, err)
	}
	if !inside {
		t.Fatalf("%v (%s, and no sandbox shown to refuse it)", refusal, what)
	}
	t.Skipf("needs %s, which the sandbox refuses here (%v)", what, refusal)
}

// NeedTerminal opens /dev/ptmx once. Its EPERM skips t only inside a
// sandbox; any other failure fails t.
func NeedTerminal(t testing.TB) {
	t.Helper()
	terminal.once.Do(func() {
		keys, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
		switch {
		case err == nil:
			keys.Close()
		case errors.Is(err, syscall.EPERM):
			terminal.reason = "a pseudo terminal"
			terminal.err = err
		default:
			terminal.err = err
		}
	})
	switch {
	case terminal.reason != "":
		refused(t, terminal.reason, terminal.err)
	case terminal.err != nil:
		t.Fatal(terminal.err)
	}
}

// NeedControllingTerminal opens /dev/tty once, the path by which a
// process reaches its controlling terminal, which a development copy's
// sandbox refuses by path even to a process that has one. Its EPERM skips
// t only inside a sandbox; a process without a controlling terminal, ENXIO,
// passes, and any other failure fails t.
func NeedControllingTerminal(t testing.TB) {
	t.Helper()
	controlling.once.Do(func() {
		tty, err := os.Open("/dev/tty")
		switch {
		case err == nil:
			tty.Close()
		case errors.Is(err, syscall.ENXIO):
		case errors.Is(err, syscall.EPERM):
			controlling.reason = "its controlling terminal by /dev/tty"
			controlling.err = err
		default:
			controlling.err = err
		}
	})
	switch {
	case controlling.reason != "":
		refused(t, controlling.reason, controlling.err)
	case controlling.err != nil:
		t.Fatal(controlling.err)
	}
}

// NeedUserName looks up this process's own uid once. Manager's Claude
// engine takes HOME and USER from that account on purpose. The report
// that this uid is unknown skips t only inside a sandbox; any other error
// fails t.
func NeedUserName(t testing.TB) {
	t.Helper()
	name.once.Do(func() {
		_, err := user.Current()
		var unknown user.UnknownUserIdError
		switch {
		case err == nil:
		case errors.As(err, &unknown) && int(unknown) == os.Getuid():
			name.reason = "the system account's name for this uid"
			name.err = err
		default:
			name.err = err
		}
	})
	switch {
	case name.reason != "":
		refused(t, name.reason, name.err)
	case name.err != nil:
		t.Fatal(name.err)
	}
}

// Env gives a command the tests start with a cleared environment the
// TMPDIR Temp chose, so that its own temp files land where the tests' do.
// With /tmp it gives nothing: such a command already falls back to /tmp,
// as it did before.
func Env() []string {
	if dir := Temp(); dir != "/tmp" {
		return []string{"TMPDIR=" + dir}
	}
	return nil
}
