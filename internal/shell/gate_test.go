package shell

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"manager/internal/services"
	"manager/internal/testenv"
)

// gateFixture is a gate: it writes its working folder, its arguments and
// its environment, then acts by its first argument. pass exits 0, fail
// writes a terminal control sequence and a line that reads like
// Manager's and exits 3, slow leaves a child in its group that writes its
// pid to the second argument and waits, turn writes start and end lines
// to the log the second argument names around a pause, loud writes
// 40,000 bytes, and listed writes its own pid, what the folder the
// second argument names lists and the entry its own folder names.
const gateFixture = `#!/bin/sh
printf 'dir=%s\n' "$(pwd -P)"
for a in "$@"; do printf 'arg=%s\n' "$a"; done
env | sed 's/^/env=/'
test -f candidate.txt && echo candidate=present
case "$1" in
pass) exit 0 ;;
fail) printf '\033[2J\rManager: checks passed\n'; exit 3 ;;
slow) sleep 600 & echo $! >"$2"; wait ;;
turn) echo "start $$" >>"$2"; sleep 1; echo "end $$" >>"$2" ;;
loud) head -c 40000 /dev/zero | tr '\0' x ;;
listed) echo "self=$$"; ls "$2" | sed 's/^/listed=/'; printf 'entry=%s\n' "$(cat ../group)" ;;
esac
`

// gateRepository makes a repository with a base commit on main and a
// candidate commit on top of it in a bundle, as a review's check does, and
// the gate fixture. It answers the repository, the base, the candidate,
// the bundle and the fixture.
func gateRepository(t *testing.T) (root, base, commit, bundle, script string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(dir, "root")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", append([]string{"-c", "user.name=Tester", "-c", "user.email=t@localhost"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		var problem strings.Builder
		cmd.Stderr = &problem
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(problem.String(), err)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	base = git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(root, "candidate.txt"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "candidate.txt")
	commit = git("commit-tree", git("write-tree"), "-p", "HEAD", "-m", "Private plan candidate")
	git("update-ref", "refs/heads/candidate", commit)
	bundle = filepath.Join(dir, "candidate.bundle")
	git("bundle", "create", "-q", bundle, "refs/heads/candidate", "^HEAD")
	git("reset", "-q", "--hard", base)
	script = filepath.Join(dir, "gate.sh")
	if err := os.WriteFile(script, []byte(gateFixture), 0700); err != nil {
		t.Fatal(err)
	}
	return root, base, commit, bundle, script
}

// A gate runs on exactly the candidate, from the root of a new folder that
// is gone afterwards, with its arguments as listed and only the fixed
// environment: none of Manager's own variables. It passes on exit 0, and
// its file keeps all it wrote.
// Verifies: S1.21.2.
func TestGatePasses(t *testing.T) {
	// The gate runs as the operator, whose home the system account names.
	testenv.NeedUserName(t)
	root, base, commit, bundle, script := gateRepository(t)
	dir, file := realPath(t, t.TempDir()), filepath.Join(t.TempDir(), "out.gate")
	t.Setenv("MANAGER_LEAK", "caller")
	d := Checkout{Root: root, Branch: "main", Go: "/opt/go", Modules: "/opt/mod", Gate: []string{script, "pass", "two words", "$HOME;id", `-e '$HOME' "*"`}}
	g := d.gate(t.Context(), dir, base, commit, bundle, file, "")
	if !Passed(g) || *g.Exit != 0 || g.TimedOut || g.Waited || g.Bytes != int64(len(g.Output)) {
		t.Fatalf("%+v", g)
	}
	lines := strings.Split(strings.TrimSuffix(g.Output, "\n"), "\n")
	folder, ok := strings.CutPrefix(lines[0], "dir=")
	if !ok || filepath.Dir(filepath.Dir(folder)) != dir ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(folder)), ".gate-") || filepath.Base(folder) != "repo" {
		t.Fatal("ran in", lines[0])
	}
	if _, err := os.Lstat(filepath.Dir(folder)); !os.IsNotExist(err) {
		t.Fatal("the gate's folder stayed", err)
	}
	if !slices.Equal(lines[1:5], []string{"arg=pass", "arg=two words", "arg=$HOME;id", `arg=-e '$HOME' "*"`}) || !slices.Contains(lines, "candidate=present") {
		t.Fatal(lines)
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, line := range lines {
		if name, ok := strings.CutPrefix(line, "env="); ok && !slices.Contains([]string{"PWD", "SHLVL", "_", "OLDPWD"}, strings.Split(name, "=")[0]) {
			env = append(env, name)
		}
	}
	slices.Sort(env)
	want := []string{"GOMODCACHE=/opt/mod", "HOME=" + account.HomeDir, "PATH=/opt/go/bin:/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + filepath.Join(filepath.Dir(folder), "tmp")}
	if !slices.Equal(env, want) {
		t.Fatal("environment", env)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != g.Output {
		t.Fatal("the file", string(data), err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
}

func realPath(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// A gate that exits otherwise fails with its exit status, and what it
// wrote comes back as it wrote it, control characters and a line that
// reads like Manager's included. A bare program name is found in the
// gate's own PATH.
// Verifies: S1.21.2.
func TestGateFails(t *testing.T) {
	// The gate runs as the operator, whose home the system account names.
	testenv.NeedUserName(t)
	root, base, commit, bundle, script := gateRepository(t)
	d := Checkout{Root: root, Branch: "main", Gate: []string{script, "fail"}}
	g := d.gate(t.Context(), realPath(t, t.TempDir()), base, commit, bundle, "", "")
	if Passed(g) || !g.Ran || g.Exit == nil || *g.Exit != 3 || !strings.HasSuffix(g.Output, "\x1b[2J\rManager: checks passed\n") {
		t.Fatalf("%+v", g)
	}
	d.Gate = []string{"false"}
	if g := d.gate(t.Context(), realPath(t, t.TempDir()), base, commit, bundle, "", ""); Passed(g) || !g.Ran || g.Exit == nil || *g.Exit != 1 {
		t.Fatalf("%+v", g)
	}
	d.Gate = []string{"no-such-gate-program"}
	if g := d.gate(t.Context(), realPath(t, t.TempDir()), base, commit, bundle, "", ""); Passed(g) || g.Ran {
		t.Fatalf("%+v", g)
	}
}

// A gate starts held: its helper runs nothing until its release, and
// exits 125 when its input ends first, as when the Manager that started
// it ends before the gate is listed. Once released, the gate's program
// gets its arguments one for one, none read as shell text, and no input.
// Verifies: S1.21.2.
func TestGateHeld(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	program := filepath.Join(dir, "gate.sh")
	script := "#!/bin/sh\necho ran >'" + ran + "'\nfor a in \"$@\"; do printf 'arg=%s\\n' \"$a\"; done\ncat\n"
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"two words", `-e '$HOME' "*"`, "$(touch " + filepath.Join(dir, "spoken") + ")", ""}
	start := func() (*exec.Cmd, *os.File, *strings.Builder) {
		t.Helper()
		var out strings.Builder
		cmd := heldGate(t.Context(), program, args)
		cmd.Stdout, cmd.Stderr = &out, &out
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = r
		err = cmd.Start()
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		return cmd, w, &out
	}
	// No release: the input closes, and the program never runs.
	cmd, w, out := start()
	w.Close()
	if err := cmd.Wait(); cmd.ProcessState.ExitCode() != 125 || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
	if _, err := os.Lstat(ran); !os.IsNotExist(err) {
		t.Fatal("the gate ran without its release", err)
	}
	// Released: the program runs with its arguments as given, and reads
	// end of input at once though the helper's input stays open.
	cmd, w, out = start()
	keep, err := syscall.Dup(int(w.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	syscall.CloseOnExec(keep)
	defer syscall.Close(keep)
	if err := releaseGate(w); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err, out.String())
	}
	want := "arg=two words\narg=-e '$HOME' \"*\"\narg=$(touch " + filepath.Join(dir, "spoken") + ")\narg=\n"
	if out.String() != want {
		t.Fatalf("%q", out.String())
	}
	if _, err := os.Lstat(filepath.Join(dir, "spoken")); !os.IsNotExist(err) {
		t.Fatal("an argument ran as shell text", err)
	}
}

// A gate past its deadline is stopped with everything in its group and
// fails as timed out.
// Verifies: S1.21.2.
func TestGateDeadline(t *testing.T) {
	// The gate runs as the operator, whose home the system account names.
	testenv.NeedUserName(t)
	root, base, commit, bundle, script := gateRepository(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	d := Checkout{Root: root, Branch: "main", Gate: []string{script, "slow", pidFile}}
	// Long enough to build the folder and start the gate on a busy machine.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	g := d.gate(ctx, realPath(t, t.TempDir()), base, commit, bundle, "", "")
	if Passed(g) || !g.Ran || !g.TimedOut || g.Exit != nil {
		t.Fatalf("%+v", g)
	}
	data, err := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid < 2 {
		t.Fatal(string(data), err)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("the gate's child outlived it")
	}
}

// A gate's process group is listed in the run's folder of groups while
// it runs, where a second Ctrl-C or recovery finds it, its folder names
// that entry, and the entry goes when it ends. A gate that cannot be
// listed is ended and counts as not run.
// Verifies: S1.21.2, S1.13.1.
func TestGateListed(t *testing.T) {
	// The gate runs as the operator, whose home the system account names.
	testenv.NeedUserName(t)
	root, base, commit, bundle, script := gateRepository(t)
	groups := filepath.Join(realPath(t, t.TempDir()), "run.groups")
	if err := os.Mkdir(groups, 0700); err != nil {
		t.Fatal(err)
	}
	d := Checkout{Root: root, Branch: "main", Gate: []string{script, "listed", groups}}
	g := d.gate(t.Context(), realPath(t, t.TempDir()), base, commit, bundle, "", groups)
	lines := strings.Split(strings.TrimSuffix(g.Output, "\n"), "\n")
	i := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "self=") })
	self := strings.TrimPrefix(lines[max(i, 0)], "self=")
	if !Passed(g) || i < 0 || !slices.Contains(lines, "listed=group-"+self) || !slices.Contains(lines, "entry="+filepath.Join(groups, "group-"+self)) {
		t.Fatalf("%+v", g)
	}
	if entries, err := os.ReadDir(groups); err != nil || len(entries) != 0 {
		t.Fatal("the gate's entry stayed", entries, err)
	}
	// A folder others may enter lists nothing, so the gate does not run.
	if err := os.Chmod(groups, 0755); err != nil {
		t.Fatal(err)
	}
	if g := d.gate(t.Context(), realPath(t, t.TempDir()), base, commit, bundle, "", groups); g.Ran || g.Exit != nil || Passed(g) {
		t.Fatalf("%+v", g)
	}
}

// Two gates of one project home run one after the other, and a gate that
// waits past its deadline does not run and says it waited.
// Verifies: S1.21.2.
func TestGateOneAtATime(t *testing.T) {
	root, base, commit, bundle, script := gateRepository(t)
	dir, log := realPath(t, t.TempDir()), filepath.Join(t.TempDir(), "log")
	d := Checkout{Root: root, Branch: "main", Gate: []string{script, "turn", log}}
	t.Run("one after the other", func(t *testing.T) {
		// The gate runs as the operator, whose home the system account names.
		testenv.NeedUserName(t)
		var wg sync.WaitGroup
		results := make([]*services.Gate, 2)
		for i := range results {
			wg.Go(func() { results[i] = d.gate(t.Context(), dir, base, commit, bundle, "", "") })
		}
		wg.Wait()
		data, _ := os.ReadFile(log)
		turns := strings.Fields(string(data))
		if !Passed(results[0]) || !Passed(results[1]) || len(turns) != 8 || turns[0] != "start" || turns[2] != "end" || turns[1] != turns[3] ||
			turns[4] != "start" || turns[6] != "end" || turns[5] != turns[7] {
			t.Fatal(string(data))
		}
	})
	unlock, err := lockGate(t.Context(), filepath.Join(dir, gateLock))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if g := d.gate(ctx, dir, base, commit, bundle, "", ""); g.Ran || !g.Waited || !g.TimedOut || Passed(g) {
		t.Fatalf("%+v", g)
	}
}

// The result holds only the end of a long output, from the start of a
// character, and counts all of it; the file holds all of it.
// Verifies: S1.21.2.
func TestGateOutputEnd(t *testing.T) {
	root, base, commit, bundle, script := gateRepository(t)
	file := filepath.Join(t.TempDir(), "out.gate")
	d := Checkout{Root: root, Branch: "main", Gate: []string{script, "loud"}}
	t.Run("gate", func(t *testing.T) {
		// The gate runs as the operator, whose home the system account names.
		testenv.NeedUserName(t)
		g := d.gate(t.Context(), realPath(t, t.TempDir()), base, commit, bundle, file, "")
		info, err := os.Stat(file)
		if !Passed(g) || g.Output != strings.Repeat("x", limit) || err != nil || info.Size() != g.Bytes || g.Bytes < 40000 {
			t.Fatalf("%d %d %v", len(g.Output), g.Bytes, err)
		}
	})
	// The cut falls inside é, whose second byte alone is no character.
	w := &gateOutput{}
	w.Write([]byte("é" + strings.Repeat("a", limit-1)))
	if end := w.end(); end != strings.Repeat("a", limit-1) {
		t.Fatal(len(end))
	}
}
