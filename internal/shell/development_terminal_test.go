package shell

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"manager/internal/testenv"
)

// A development command can allocate a pseudo terminal and write through
// it, though tty fails there, as tty reads the list of devices in /dev,
// and id -un prints only the number, as no directory service is
// reachable. By path it can open only the pseudo terminals it allocated:
// another one, /dev/console and /dev/tty stay refused, as do the notification center's
// mach service and loopback. It can set the attributes of a terminal it
// allocated and, from a child in a session of its own, take it as
// controlling terminal, but not push input into it. On a terminal handed to it already
// open, it can read, write and read the attributes, but setting them,
// taking it as controlling terminal and pushing input fail with EPERM.
// Verifies: F1.21.
func TestDevelopmentTerminal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	testenv.NeedSandbox(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(tmp, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "fixture"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{14})
	t.Cleanup(func() { dropTemp(c.store + ".dev") })
	// A terminal the test allocates outside the sandbox, which the test
	// itself can open, so a refusal inside is the sandbox's.
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	fd := int(master.Fd())
	var st unix.Stat_t
	if err := errors.Join(unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0), unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0), unix.Fstat(fd, &st)); err != nil {
		t.Fatal(err)
	}
	other := fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev)))
	if slave, err := os.OpenFile(other, os.O_RDWR|syscall.O_NOCTTY, 0); err != nil {
		t.Fatal(other, err)
	} else {
		slave.Close()
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if conn, err := listener.Accept(); err == nil {
			accepted <- struct{}{}
			conn.Close()
		}
	}()
	var s Session
	defer s.Close()
	develop := func(code string) string {
		t.Helper()
		got, err := s.develop(t.Context(), c, code)
		if err != nil {
			t.Fatal(code, err)
		}
		return got
	}
	// script allocates the terminal and copies what the shell writes to it.
	// The open pipe keeps script from sending end-of-file while the shell runs.
	// On purpose tty cannot name the terminal: that reads the list of /dev,
	// which stays refused.
	got := develop(`sleep 2 | script -q /dev/null /bin/sh -c 'tty; test -t 0 && test -t 1 && echo through' | tr -d '\r'`)
	if !regexp.MustCompile(`^exit=0\nnot a tty\nthrough\n$`).MatchString(got) {
		t.Fatalf("%q", got)
	}
	if got := develop("id -un"); got != fmt.Sprintf("exit=0\n%d\n", os.Getuid()) {
		t.Fatalf("%q, want the number", got)
	}
	// Each refusal must be the sandbox's, not a missing device or terminal.
	try := fmt.Sprintf(`T=%s
for try in ": <$T" ": >$T" ": </dev/console" ": >/dev/console" ": </dev/tty" ": >/dev/tty" "nc -zv -G 2 127.0.0.1 %d"; do
	if err=$( (eval "$try") 2>&1 >/dev/null); then echo "allowed: $try"; else case $err in *"Operation not permitted"*) ;; *) echo "other: $try: $err";; esac; fi
done
notifyutil -p manager.test`, other, listener.Addr().(*net.TCPAddr).Port)
	if got := develop(try); got != "exit=0\nmanager.test: Failed with code 9\n" {
		t.Fatal(got)
	}
	// Manager hands a command only a pipe and its output writer (F1.19),
	// so this starts the same sandboxed shell directly, with the test's
	// terminal open as descriptor 3. The probe is this test binary, put in
	// the copy, as the sandbox runs nothing from the test's own folder.
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(c.store+".dev", "tmp", "probe")
	if err := errors.Join(os.MkdirAll(filepath.Dir(probe), 0700), os.WriteFile(probe, self, 0700)); err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(other, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(other, err)
	}
	defer slave.Close()
	// Outside the sandbox the descriptor is a terminal whose attributes the
	// test can read and set, and the kernel answers TIOCSTI on a terminal
	// that is not the caller's own with EACCES, so EPERM inside is the
	// sandbox's.
	attributes, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetTermios(int(slave.Fd()), unix.TIOCSETA, attributes); err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(slave.Fd()), unix.TIOCSTI, 'x'); err == unix.EPERM {
		t.Fatal("TIOCSTI outside the sandbox:", err)
	}
	// A line for the probe to read.
	if _, err := master.WriteString("x\n"); err != nil {
		t.Fatal(err)
	}
	cmd, err := c.Checkout.command(t.Context(), c.store+".dev")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd.Env = append(cmd.Env, "MANAGER_TERMINAL_PROBE=1")
	cmd.ExtraFiles = []*os.File{slave}
	cmd.Stdin = strings.NewReader("exec ../tmp/probe " + probeMarker)
	cmd.Stdout = &out
	// The sandboxed shell prints a dot once the profile is applied.
	want := `.handed read: "x\n" <nil>
handed write: <nil>
handed attributes: <nil>
handed set attributes: operation not permitted
handed control: operation not permitted
handed injection: operation not permitted
own set attributes: <nil>
own control: <nil>
own injection: operation not permitted
`
	if err := cmd.Run(); err != nil || out.String() != want {
		t.Fatalf("%v %q", err, out.String())
	}
	select {
	case <-accepted:
		t.Fatal("the command reached loopback")
	default:
	}
}

// probeMarker is the first argument TestDevelopmentTerminal passes when it
// starts this binary as the terminal probe.
const probeMarker = "manager-terminal-probe"

// TestMain runs the terminal probe instead of the tests only when
// TestDevelopmentTerminal starts this binary inside the sandbox: with the
// marker as first argument and MANAGER_TERMINAL_PROBE set. Anything else
// runs the tests, so an inherited variable cannot replace them.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == probeMarker && os.Getenv("MANAGER_TERMINAL_PROBE") != "" {
		terminalProbe()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// terminalProbe tries terminal calls on the terminal handed to it as
// descriptor 3 and on a pair it allocates itself, and prints each result.
func terminalProbe() {
	// The test writes the line before it starts the probe, so it is
	// already waiting; 5 seconds bound a missing one well inside the test's time.
	buf := make([]byte, 16)
	n, err := -1, error(unix.ETIMEDOUT)
	if ready, perr := unix.Poll([]unix.PollFd{{Fd: 3, Events: unix.POLLIN}}, 5000); perr != nil {
		err = perr
	} else if ready > 0 {
		n, err = unix.Read(3, buf)
	}
	fmt.Printf("handed read: %q %v\n", buf[:max(n, 0)], err)
	_, err = unix.Write(3, []byte("w"))
	fmt.Printf("handed write: %v\n", err)
	attributes, err := unix.IoctlGetTermios(3, unix.TIOCGETA)
	fmt.Printf("handed attributes: %v\n", err)
	if err == nil {
		fmt.Printf("handed set attributes: %v\n", unix.IoctlSetTermios(3, unix.TIOCSETA, attributes))
	}
	// A child in a session of its own takes the terminal as its
	// controlling terminal before it runs true, which writes nothing.
	control := exec.Command("/usr/bin/true")
	control.ExtraFiles = []*os.File{os.NewFile(3, "terminal")}
	control.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
	err = control.Run()
	var errno syscall.Errno
	if errors.As(err, &errno) {
		err = errno
	}
	fmt.Printf("handed control: %v\n", err)
	fmt.Printf("handed injection: %v\n", unix.IoctlSetPointerInt(3, unix.TIOCSTI, 'x'))
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		fmt.Println("own:", err)
		return
	}
	defer master.Close()
	fd := int(master.Fd())
	var st unix.Stat_t
	if err := errors.Join(unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0), unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0), unix.Fstat(fd, &st)); err != nil {
		fmt.Println("own:", err)
		return
	}
	own, err := os.OpenFile(fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev))), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		fmt.Println("own:", err)
		return
	}
	defer own.Close()
	attributes, err = unix.IoctlGetTermios(int(own.Fd()), unix.TIOCGETA)
	if err != nil {
		fmt.Println("own attributes:", err)
		return
	}
	attributes.Lflag &^= unix.ECHO | unix.ICANON
	fmt.Printf("own set attributes: %v\n", unix.IoctlSetTermios(int(own.Fd()), unix.TIOCSETA, attributes))
	// A child in a session of its own takes the probe's own terminal as its
	// controlling terminal and runs true, which writes nothing, so it leaves
	// no unread output that would block its exit.
	control = exec.Command("/usr/bin/true")
	control.ExtraFiles = []*os.File{own}
	control.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
	err = control.Run()
	if errors.As(err, &errno) {
		err = errno
	}
	fmt.Printf("own control: %v\n", err)
	fmt.Printf("own injection: %v\n", unix.IoctlSetPointerInt(int(own.Fd()), unix.TIOCSTI, 'x'))
}

// A command that runs a long sleep under script and outlives its deadline
// is ended, and the sleep, which script put in a session of its own outside
// the command's process group, is gone within a few seconds: script dies
// with the group, the terminal's master closes and the kernel hangs up the
// session. Verifies: F1.21.
func TestDevelopmentTerminalHangup(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	testenv.NeedSandbox(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(tmp, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "fixture"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{15})
	t.Cleanup(func() { dropTemp(c.store + ".dev") })
	var s Session
	defer s.Close()
	bound := developDeadline
	defer func() { developDeadline = bound }()
	developDeadline = 2 * time.Second
	// The open pipe keeps script from sending end-of-file; the sleep under
	// script prints its process id first.
	got, err := s.develop(t.Context(), c, `sleep 600 | script -q /dev/null /bin/sh -c 'echo $$; exec sleep 600'`)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^exit=stopped\n([0-9]+)\r?\n`).FindStringSubmatch(got)
	if m == nil || !strings.HasSuffix(got, fmt.Sprintf(deadlineCut, 2)) {
		t.Fatalf("%q", got)
	}
	pid, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); unix.Kill(pid, 0) != unix.ESRCH; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			unix.Kill(pid, unix.SIGKILL)
			t.Fatal("the sleep under script outlived its command by 5 seconds")
		}
	}
}
