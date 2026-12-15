package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/internal/testenv"
)

// hostSandbox registers the terminal example as the named project terminal,
// with its private file filled in as the example says and the protocol
// fixture standing in for the Claude CLI. It returns the connections path,
// the login folder, the folder the operator talks from and the operator's
// environment, whose HOME holds a login profile.
func hostSandbox(t *testing.T) (s sandbox, path, login, folder string, env []string) {
	t.Helper()
	s = newSandbox(t)
	root := realDir(t)
	exe := filepath.Join(root, "claude")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s.dir, s.project = filepath.Join(root, "team"), "terminal"
	if err := os.CopyFS(s.dir, os.DirFS("../examples/terminal")); err != nil {
		t.Fatal(err)
	}
	s.run("compose", "apply")
	path, login = s.run("connection", "path"), realDir(t)
	example := read(t, filepath.Join(s.dir, "connections.example.yaml"))
	write(t, path, strings.NewReplacer("/absolute/path/to/claude-profile", login, "/absolute/path/to/claude", exe).Replace(example))
	home := realDir(t)
	write(t, filepath.Join(home, ".profile"), "export PROFILE_MARK=from-login-profile\n")
	return s, path, login, realDir(t), []string{"HOME=" + home, "SHELL=/bin/sh", "PATH=/usr/bin:/bin"}
}

// talk starts manager session terminal with these arguments in the
// operator's folder and environment. Its output and errors share one
// buffer, so their order stays as written.
func talk(ctx context.Context, s sandbox, folder string, env []string, out *bytes.Buffer, args ...string) *exec.Cmd {
	cmd := s.command(ctx, append([]string{"session", "terminal"}, args...)...)
	cmd.Dir, cmd.Env = folder, append(cmd.Env, env...)
	cmd.Stdout, cmd.Stderr = out, out
	return cmd
}

// inOrder checks that each pattern matches a line of out, each on a later
// line than the one before.
func inOrder(t *testing.T, out string, patterns ...string) {
	t.Helper()
	lines := strings.Split(out, "\n")
	at := 0
	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		i := slices.IndexFunc(lines[at:], re.MatchString)
		if i < 0 {
			t.Fatalf("no line %q after line %d of\n%s", pattern, at, out)
		}
		at += i + 1
	}
}

// meterPattern is the meter line text mode prints after a turn of the
// protocol fixture, which reports 15 tokens and no cost.
const meterPattern = `^Manager meter: 1 model call, 15 tokens, .*\d+s elapsed$`

// Everything a run of an Actor with a host shell is sent, on either
// engine, names its notes $MANAGER_NOTES: the instruction, the envelope
// with its notes and record lines, the tool server's instructions and each
// tool's description. None names $HOME/MEMORY.md, which is the operator's
// own home there, or /work, a container's. Notes written where the
// instruction says come back at the next run, and $MANAGER_RECORD, which
// the record line names, holds the Actor's record in its shell.
// Verifies: S1.21.5.
func TestHostShellNames(t *testing.T) {
	for _, engine := range []string{"claude", "docker-agent"} {
		t.Run(engine, func(t *testing.T) {
			if engine == "claude" {
				testenv.NeedUserName(t)
			}
			s, path, login, folder, env := hostSandbox(t)
			write(t, path, strings.Replace(read(t, path), "driver: claude", "driver: "+engine, 1))
			var out bytes.Buffer
			// Each turn is the first of its own session: on a Claude CLI
			// account a later turn of one session continues the CLI's
			// conversation, which already holds the notes and record line.
			for _, line := range []string{"host fixture names\n", "host fixture names again\n"} {
				cmd := talk(t.Context(), s, folder, env, &out)
				cmd.Stdin = strings.NewReader(line)
				if err := cmd.Run(); err != nil {
					t.Fatal(err, out.String())
				}
			}
			record := `^\d{8}T\d{6}\.\d{3}Z-[0-9A-Z]+\.txt$`
			inOrder(t, out.String(), `^exit=0$`, record, meterPattern, `^exit=0$`, record, record, meterPattern)
			sent := read(t, filepath.Join(login, "sent"))
			if strings.Contains(sent, "MEMORY.md") || regexp.MustCompile(`/work\b`).MatchString(sent) ||
				strings.Count(sent, "Memory, when present, is $MANAGER_NOTES as this run started") != 2 ||
				!strings.Contains(sent, `"memory":"[No notes yet: there is no $MANAGER_NOTES.]"`) || !strings.Contains(sent, `"memory":"named\n"`) ||
				!strings.Contains(sent, `"record":"$MANAGER_RECORD in your shell holds Manager's record of your earlier runs`) ||
				!strings.Contains(sent, "Manager shows you the file $MANAGER_NOTES names") {
				t.Fatal(sent)
			}
		})
	}
}

// An Actor with a host shell works in the folder of the operator's own
// session, through the operator's login shell. Text mode shows each command
// as it starts, with control characters as escapes, and its exit, and a
// meter line after every turn that ran. The run
// keeps its record and long output under Manager's home, keyed by the
// Actor, and notes written where MANAGER_NOTES says come back at the next
// start. Ctrl-C ends a turn and its command, and the next turn runs.
// Verifies: S1.21.5, S1.13.1.
func TestHostShell(t *testing.T) {
	testenv.NeedUserName(t)
	s, path, _, folder, env := hostSandbox(t)
	var out bytes.Buffer
	first := talk(t.Context(), s, folder, env, &out)
	first.Stdin = strings.NewReader("host fixture\n")
	if err := first.Run(); err != nil {
		t.Fatal(err, out.String())
	}
	inOrder(t, out.String(), `^\$ pwd \(\+1 more line\)$`, `^exit 0$`, `^\$ head -c 17000 /dev/zero \| tr '\\\\0' x$`, `^exit 0$`,
		`^\$ printf 'host-note-marker\\\\n' >"\$MANAGER_NOTES"$`, `^exit 0$`, `^\$ echo erased\\x1b\[2K\\x0d\$ true$`, `^exit 0$`,
		`^exit=0$`, `^`+regexp.QuoteMeta(folder)+`$`, `^from-login-profile$`, meterPattern)
	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Fatalf("a command reached the terminal raw: %q", out.String())
	}
	home := filepath.Dir(path)
	key := sha256.Sum256([]byte(`["host-v1","terminal"]`))
	store := filepath.Join(home, "workspaces", hex.EncodeToString(key[:]))
	if kept, err := filepath.Glob(filepath.Join(store+".out", "*")); err != nil || len(kept) != 1 || len(read(t, kept[0])) != 17000 {
		t.Fatal("no long output file", kept, err)
	}
	if notes := read(t, filepath.Join(store+".notes", "MEMORY.md")); notes != "host-note-marker\n" {
		t.Fatal(notes)
	}
	var id string
	for _, p := range s.registry().Processes {
		if p.Actor == "terminal" && p.Status == "succeeded" {
			id = p.ID
		}
	}
	file := recordOf(t, home, id)
	got := readRecord(t, file)
	kinds := []string{}
	for _, e := range got {
		kinds = append(kinds, e.kind)
	}
	if !slices.Equal(kinds, []string{"start", "request", "command", "result", "command", "result", "command", "result", "command", "result", "answer", "end"}) ||
		got[2].body != "pwd\necho \"$PROFILE_MARK\"" || got[3].body != "exit=0\n"+folder+"\nfrom-login-profile\n" || filepath.Dir(file) != store+".record" {
		t.Fatalf("%q", got)
	}

	// The next conversation: Ctrl-C ends a held command's turn, and the
	// turn after it starts on the notes the first run wrote.
	out.Reset()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	second := talk(ctx, s, folder, env, &out)
	stdin, err := second.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(stdin, "host fixture hold\n")
	held := filepath.Join(folder, "held")
	for data, _ := os.ReadFile(held); !bytes.HasSuffix(data, []byte("\n")); data, _ = os.ReadFile(held) {
		if ctx.Err() != nil {
			t.Fatal("the held command never started", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(read(t, held)))
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	io.WriteString(stdin, "host fixture notes\n")
	stdin.Close()
	if err := second.Wait(); err != nil {
		t.Fatal(err, out.String())
	}
	inOrder(t, out.String(), `^\$ echo \$\$ >held; exec sleep 600$`, `^failed: host shell stopped`, `^interrupted$`, `^Manager meter: `, `^\$ exit 3$`, `^exit 3$`, `^exit=3 notes seen$`, meterPattern)
	for syscall.Kill(pid, 0) == nil {
		if ctx.Err() != nil {
			t.Fatal("Ctrl-C left the command running")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A second Ctrl-C before a turn has ended ends Manager at once with status
// 130 and kills what the turn started, on either engine, and says what it
// killed. Here a process of the engine's group ignores SIGTERM and holds
// the engine's output, Manager's tool server runs in a group of its own
// with its input held open, so it never sees the engine end, and its
// command ignores SIGTERM and has put a child in its group. Only the
// process that holds the server's input, which left the engine's group, is
// out of reach, and the message says so.
// Verifies: S1.13.1.
func TestHostShellSecondInterrupt(t *testing.T) {
	for _, engine := range []string{"claude", "docker-agent"} {
		t.Run(engine, func(t *testing.T) {
			if engine == "claude" {
				testenv.NeedUserName(t)
			}
			s, path, login, folder, env := hostSandbox(t)
			write(t, path, strings.Replace(read(t, path), "driver: claude", "driver: "+engine, 1))
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			var out bytes.Buffer
			cmd := talk(ctx, s, folder, env, &out)
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			io.WriteString(stdin, "host fixture kill\n")
			// await waits for the fixture to name a process in the file at
			// path.
			await := func(path string) int {
				for data, _ := os.ReadFile(path); !bytes.HasSuffix(data, []byte("\n")); data, _ = os.ReadFile(path) {
					if ctx.Err() != nil {
						t.Fatal("no", path, out.String())
					}
					time.Sleep(20 * time.Millisecond)
				}
				pid, err := strconv.Atoi(strings.TrimSpace(read(t, path)))
				if err != nil || pid <= 1 {
					t.Fatal(path, err)
				}
				return pid
			}
			pids := map[string]int{}
			for _, name := range []string{"engine", "helper", "server", "holder"} {
				pids[name] = await(filepath.Join(login, name))
			}
			for _, name := range []string{"command", "child"} {
				pids[name] = await(filepath.Join(folder, name))
			}
			// The holder is out of reach by design; a failed run must not
			// leave the others behind for ten minutes either.
			t.Cleanup(func() {
				for name, pid := range pids {
					if name == "holder" || t.Failed() {
						syscall.Kill(pid, syscall.SIGKILL)
					}
				}
			})
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			// The first Ctrl-C has reached the turn once the engine has its
			// SIGTERM, which a stop sends the engine's whole group, or has
			// ended.
			for _, err := os.Stat(filepath.Join(login, "terminated")); err != nil && syscall.Kill(pids["engine"], 0) == nil; _, err = os.Stat(filepath.Join(login, "terminated")) {
				if ctx.Err() != nil {
					t.Fatal("the first Ctrl-C did not stop the turn", out.String())
				}
				time.Sleep(20 * time.Millisecond)
			}
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 130 || ctx.Err() != nil {
				t.Fatal("a second Ctrl-C did not end Manager", err, out.String())
			}
			inOrder(t, out.String(), "^killed: the engine's process group, Manager's tool server and 1 running command's process group; a second Ctrl-C ended Manager. Run manager session terminal to talk again$",
				"^A signal reaches no command inside a container and no process that left its command's group$")
			for _, name := range []string{"engine", "helper", "server", "command", "child"} {
				for syscall.Kill(pids[name], 0) == nil {
					if ctx.Err() != nil {
						t.Fatal("the turn's", name, "outlived Manager")
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
		})
	}
}

// Only the operator's own foreground session in text mode runs an Actor
// with a host shell. Every other way in is refused before any engine
// starts, and each refusal says what to do instead. A host shell beside
// another shell grant, or several tasks at once, is refused too. inspect
// shows the grant: as text on a terminal, and as host_shell in JSON.
// Verifies: S1.21.5.
func TestHostShellRefusals(t *testing.T) {
	s, path, login, folder, env := hostSandbox(t)
	workspace := strings.Repeat("a", 64)
	for reason, body := range map[string]string{
		"foreground": `{"version":1,"request_id":"run","input":{"prompt":"host fixture"}}`,
		"board":      `{"version":1,"request_id":"board","project":"one","workspace_id":"` + workspace + `","scope":"app","input":{"prompt":"host fixture"}}`,
		"handoff":    `{"version":1,"request_id":"capture","project":"one","workspace_id":"` + workspace + `","capture_changes":true,"input":{"prompt":"host fixture"}}`,
	} {
		if res := s.task("terminal", body, false); res.Error != "host_shell_refused" || res.Cause == nil || res.Cause.Reason != reason {
			t.Fatal(reason, res)
		}
	}
	refused := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		cmd := talk(t.Context(), s, folder, env, &out, args...)
		cmd.Stdin = strings.NewReader("host fixture\n")
		cmd.Run()
		if !strings.Contains(out.String(), want) {
			t.Fatal(args, out.String())
		}
	}
	refused("host_shell_refused cause=foreground: talk to it in manager session ACTOR on your own terminal", "--json")
	refused("host_shell_refused cause=foreground: talk to it in manager session ACTOR on your own terminal", "--detach")
	if out, err := s.command(t.Context(), "start", "terminal").CombinedOutput(); err == nil || !strings.Contains(string(out), "talk to the Actor there") {
		t.Fatal("kept an Agent with a host shell online", string(out))
	}
	contains(t, s.run("inspect", "terminal", "--json"), `"host_shell": true`, `"shell_workspace": "host"`)

	team := read(t, filepath.Join(s.dir, "compose.yaml"))
	write(t, filepath.Join(s.dir, "compose.yaml"), team+"    limits: {concurrency: 2}\n")
	s.run("compose", "apply")
	refused("host_shell_refused cause=instances: let the Actor run one task at a time")
	write(t, filepath.Join(s.dir, "compose.yaml"), team)
	s.run("compose", "apply")
	private := read(t, path)
	write(t, path, strings.Replace(private, "    host_shell: true\n", "    host_shell: true\n    development: {app: {root: "+folder+", branch: main}}\n", 1))
	refused("connection_invalid")
	write(t, path, private)
	// No engine run started, nor even a readiness check.
	if started, err := os.ReadFile(filepath.Join(login, "started")); !os.IsNotExist(err) {
		t.Log(string(started))
		t.Fatal("an engine started for a refused way in")
	}
}
