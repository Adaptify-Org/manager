package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"manager/internal/testenv"
)

// pseudoTerminal opens a pseudo terminal, so that a session reading tty
// takes its input for a person's: what the test writes to keys arrives as
// typed lines, and "\x04" at the start of a line, Ctrl-D, ends the input.
func pseudoTerminal(t *testing.T) (keys, tty *os.File) {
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
	tty, err = os.OpenFile(string(name[:bytes.IndexByte(name[:], 0)]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tty.Close() })
	return keys, tty
}

// screen keeps what a session prints, for a test to wait on while the
// session runs.
type screen struct {
	mu   sync.Mutex
	text []byte
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text = append(s.text, p...)
	return len(p), nil
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.text)
}

// await waits until the screen shows pattern after its first at bytes. It
// returns where the match ends and the match's groups.
func (s *screen) await(ctx context.Context, t *testing.T, at int, pattern string) (int, []string) {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for {
		text := s.String()
		if m := re.FindStringSubmatchIndex(text[at:]); m != nil {
			var groups []string
			for i := 0; i < len(m); i += 2 {
				groups = append(groups, text[at+m[i]:at+m[i+1]])
			}
			return at + m[1], groups
		}
		if ctx.Err() != nil {
			t.Fatalf("no %q after byte %d of\n%s", pattern, at, text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A permission prompt at the terminal ends with its turn. Ctrl-C at the
// prompt, or at its "always" confirm step, ends the turn and decides
// nothing; the next turn runs. The end of input at either step denies the
// request; the turn prints its answer, and the session ends cleanly.
// Verifies: S1.13.1, F2.18.
func TestSessionPermissionPrompt(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s := newSandbox(t)
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  asker: {identity: app, role: builder, agentfile: Asker, connection: work, networks: [team]}\n", 1)
	write(t, filepath.Join(s.dir, "Asker"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [request]}\n")
	messageSetup(s, doc)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  work: {actor: asker, identity: app, role: builder, accounts: [main], networks: [team], mcp: {manager: [request]}}
`, exe, dir))
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	start := func() (*exec.Cmd, func(string), *screen) {
		keys, tty := pseudoTerminal(t)
		cmd := s.command(ctx, "session", "asker")
		out := &screen{}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		press := func(typed string) {
			if _, err := keys.WriteString(typed); err != nil {
				t.Fatal(err)
			}
		}
		return cmd, press, out
	}
	const prompt = `Type once (\w{6}), run \w{6}, always \w{6}, or Enter to deny > `
	codes := map[string]string{}

	// Ctrl-C at the prompt, then at its confirm step: each ends its turn,
	// and the next turn runs.
	cmd, press, out := start()
	press("check\n")
	at, m := out.await(ctx, t, 0, prompt)
	codes[m[1]] = "expired"
	cmd.Process.Signal(os.Interrupt)
	at, _ = out.await(ctx, t, at, `(?m)^interrupted$`)
	press("check again\n")
	at, m = out.await(ctx, t, at, prompt)
	codes[m[1]] = "expired"
	press("always " + m[1] + "\n")
	at, _ = out.await(ctx, t, at, `(?s)New private file permission-.*\.compose\.yaml for all future runs\n.*Type confirm `+m[1]+` to save > `)
	cmd.Process.Signal(os.Interrupt)
	at, _ = out.await(ctx, t, at, `(?m)^interrupted$`)
	press("check once more\n")
	at, m = out.await(ctx, t, at, prompt)
	press("once " + m[1] + "\n")
	out.await(ctx, t, at, `(?m)^received$`)
	press("\x04")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err, out.String())
	}

	// The end of input at the prompt, then at its confirm step: each denies,
	// and the turn answers before the session ends.
	for _, always := range []bool{false, true} {
		cmd, press, out := start()
		press("deny this\n")
		at, m := out.await(ctx, t, 0, prompt)
		codes[m[1]] = "denied"
		if always {
			press("always " + m[1] + "\n")
			at, _ = out.await(ctx, t, at, `Type confirm `+m[1]+` to save > `)
		}
		press("\x04")
		out.await(ctx, t, at, `(?m)^declined$`)
		if err := cmd.Wait(); err != nil {
			t.Fatal(err, out.String())
		}
	}

	var rows []approval
	if err := json.Unmarshal([]byte(s.run("permissions", "--all", "--json")), &rows); err != nil {
		t.Fatal(err)
	}
	for _, q := range rows {
		if want, ok := codes[q.ID[:6]]; ok && q.State == want {
			delete(codes, q.ID[:6])
		}
	}
	if len(codes) != 0 {
		t.Fatal("requests not decided as they should be", codes, rows)
	}
}
