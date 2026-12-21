package shell

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"manager/internal/testenv"

	"golang.org/x/sys/unix"
)

// pseudoTerminal opens a new pseudo-terminal, neither end of which becomes
// the test's own terminal, and returns its terminal end.
func pseudoTerminal(t *testing.T) *os.File {
	t.Helper()
	testenv.NeedTerminal(t)
	keys, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { keys.Close() })
	ioctl := func(request uintptr, arg unsafe.Pointer) syscall.Errno {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, keys.Fd(), request, uintptr(arg))
		return errno
	}
	// 128 bytes is the size of the name TIOCPTYGNAME writes.
	var name [128]byte
	if ioctl(syscall.TIOCPTYGRANT, nil) != 0 || ioctl(syscall.TIOCPTYUNLK, nil) != 0 || ioctl(syscall.TIOCPTYGNAME, unsafe.Pointer(&name[0])) != 0 {
		t.Fatal("no pseudo terminal")
	}
	tty, err := os.OpenFile(string(name[:bytes.IndexByte(name[:], 0)]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close() })
	return tty
}

// A kill that names the foreground process group of Manager's terminal
// sends nothing: there the operator's own shell or editor may run. The
// test runs itself again as the leader of a session on a pseudo-terminal,
// puts a process group of its own in that terminal's foreground, and asks
// KillGroup to end it.
// Verifies: S1.13.1.
func TestForegroundSpared(t *testing.T) {
	if os.Getenv("MANAGER_FOREGROUND_CHECK") == "1" {
		held := leader(t)
		pgid := held.Process.Pid
		if err := unix.IoctlSetPointerInt(0, unix.TIOCSPGRP, pgid); err != nil || foreground() != pgid {
			t.Fatal("no foreground group", err, foreground())
		}
		if err := KillGroup(pgid, syscall.SIGKILL); err != errSpared || !running(held) {
			t.Fatal("the terminal's foreground group got the signal", err)
		}
		return
	}
	// KillGroup finds the foreground group by /dev/tty, as the run again
	// does.
	testenv.NeedControllingTerminal(t)
	var out bytes.Buffer
	cmd := exec.Command(os.Args[0], "-test.run=^TestForegroundSpared$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), "MANAGER_FOREGROUND_CHECK=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = pseudoTerminal(t), &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Run(); err != nil || !strings.Contains(out.String(), "--- PASS: TestForegroundSpared") {
		t.Fatal(err, out.String())
	}
}
