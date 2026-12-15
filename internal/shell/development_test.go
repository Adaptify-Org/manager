package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Verifies: F1.21, S1.21.1.
func TestDevelopment(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(tmp, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, value string) {
		if err := os.WriteFile(filepath.Join(source, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("hello", "initial\n")
	for _, args := range [][]string{{"init", "-b", "feature/example"}, {"add", "hello"}, {"-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "fixture"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	write("private", "excluded")
	d := Checkout{Root: source, Branch: "feature/example"}
	testRoot := filepath.Join(tmp, "startup")
	for _, name := range []string{"home", "repo", "tmp"} {
		if err := os.MkdirAll(filepath.Join(testRoot, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := d.command(t.Context(), testRoot, "echo started").CombinedOutput(); err != nil || string(data) != ".started\n" {
		t.Fatalf("startup %v %q", err, data)
	}
	c := Config{Persist: true, Checkout: d}.Bind(tmp, [32]byte{1})
	var s, other Session
	defer s.Close()
	defer other.Close()
	run := func(session *Session, config Config, code, want string) {
		t.Helper()
		got, err := session.develop(t.Context(), config, code)
		if err != nil || got != want {
			t.Fatalf("got %q %v, want %q", got, err, want)
		}
	}
	run(&s, c, "cat hello; git branch --show-current; git remote; test ! -e private", "exit=0\ninitial\nrunner/0100000000000000\n")
	run(&s, c, fmt.Sprintf("ln -s %q outside; test ! -r outside && ! cat outside 2>/dev/null && ! (echo fail > outside) 2>/dev/null", source+"/private"), "exit=0\n")
	run(&s, c, "echo changed >hello; git add hello && git commit -qm local && git show HEAD:hello", "exit=0\nchanged\n")
	run(&s, c, "test ! -r ../other/home && test ! -w ../../ && test ! -r "+source+"/hello", "exit=0\n")
	run(&s, c, "echo result >note; exit 7", "exit=7\n")
	if _, err := other.develop(t.Context(), c, "false"); err != busyWorkspace {
		t.Fatalf("lock error: %v", err)
	}
	s.Close()
	run(&other, c, "cat note hello", "exit=0\nresult\nchanged\n")
	var next Session
	defer next.Close()
	run(&next, c.Bind(tmp, [32]byte{2}), "cat hello; test ! -e note", "exit=0\ninitial\n")
	for name, want := range map[string]string{"private": "excluded", "hello": "initial\n"} {
		if b, err := os.ReadFile(filepath.Join(source, name)); err != nil || string(b) != want {
			t.Fatal("source changed")
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := next.develop(cancelled, c, "echo no"); err == nil {
		t.Fatal("ran after cancellation")
	}
	t.Run("handoff", func(t *testing.T) {
		if _, err := c.Capture(t.Context()); err == nil {
			t.Fatal("captured a locked workspace")
		}
		run(&other, c, "printf '\\000binary' >bytes; echo staged >note; git add note; echo unstaged >note; echo private >$HOME/MEMORY.md; echo ignored >.gitignore; touch ignored", "exit=0\n")
		other.Close()
		change, err := c.Capture(t.Context())
		if err != nil || len(change.ID) != 64 {
			t.Fatal("capture", err)
		}
		again, err := c.Capture(t.Context())
		if err != nil || change.ID != again.ID {
			t.Fatal("unstable capture", err)
		}
		target := c.Bind(tmp, [32]byte{2}).Review("unique")
		cleanup, err := target.Stage(t.Context(), change)
		if err != nil {
			t.Fatal("stage", err)
		}
		defer cleanup()
		var review, source Session
		defer review.Close()
		defer source.Close()
		run(&review, target, "git show :hello && git show :note && test $(wc -c < bytes) -eq 7 && test ! -f $HOME/MEMORY.md && test ! -f ignored && echo redone >hello", "exit=0\nchanged\nunstaged\n")
		run(&next, c.Bind(tmp, [32]byte{2}), "cat hello; test ! -f note", "exit=0\ninitial\n")
		run(&source, c, "git show :note; cat note hello; mkdir private-dir; touch private-dir/.env", "exit=0\nstaged\nunstaged\nchanged\n")
		source.Close()
		if _, err := c.Capture(t.Context()); err == nil {
			t.Fatal("accepted private file")
		}
	})
}

// A development command past the output limit runs on and answers with
// its real status, the head and tail of its output, a marker in sed's line
// numbers and its sizes. One past its own deadline or outputCap is stopped
// with an answer, and the copy takes the next command. Output that ends at
// the limit is whole, and a stop from the parent still fails.
// Verifies: F1.21.
func TestDevelopmentLimits(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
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
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{4})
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
	if got := develop("head -c 17000 /dev/zero | tr '\\0' x; exit 4"); !strings.HasPrefix(got, "exit=4\nxxx") || !strings.Contains(got, "x\n[line 1, ") ||
		!strings.HasSuffix(got, "x\n"+sizes(17000, "1 line")) || len(got) > limit {
		t.Fatal(len(got), got[max(0, len(got)-200):])
	}
	var seq strings.Builder
	for i := 1; i <= 100000; i++ {
		fmt.Fprintf(&seq, "%d\n", i)
	}
	whole := seq.String()
	shortened(t, develop("seq 1 100000"), "exit=0\n", whole, sizes(len(whole), "100000 lines"))
	if got := develop("yes"); !strings.HasPrefix(got, "exit=stopped\ny\ny\n") || len(got) > limit ||
		!strings.HasSuffix(got, "y\n"+sizes(outputCap, "4194304 lines")+"\n"+capCut) {
		t.Fatal(len(got), got[max(0, len(got)-300):])
	}
	if got := develop("echo next"); got != "exit=0\nnext\n" {
		t.Fatal(got)
	}
	if got := develop("head -c 16384 /dev/zero | tr '\\0' y"); got != "exit=0\n"+strings.Repeat("y", limit) {
		t.Fatal(len(got))
	}
	bound := developDeadline
	defer func() { developDeadline = bound }()
	developDeadline = time.Second
	if got := develop("printf early; sleep 30"); got != "exit=stopped\nearly\n"+fmt.Sprintf(deadlineCut, 1) {
		t.Fatal(got)
	}
	shortened(t, develop("seq 1 100000; sleep 30"), "exit=stopped\n", whole, sizes(len(whole), "100000 lines")+"\n"+fmt.Sprintf(deadlineCut, 1))
	if got := develop("echo next"); got != "exit=0\nnext\n" {
		t.Fatal(got)
	}
	developDeadline = bound
	stopped, stop := context.WithCancel(t.Context())
	time.AfterFunc(500*time.Millisecond, stop)
	if got, err := s.develop(stopped, c, "printf early; sleep 30"); err == nil || got != "" {
		t.Fatal("answered a stop from the parent", got)
	}
	if got := develop("echo next"); got != "exit=0\nnext\n" {
		t.Fatal(got)
	}
}

// Verifies: F1.21, S1.21.2.
// The optional application check only tests a disposable working copy.
func TestDevelopmentTools(t *testing.T) {
	source := os.Getenv("MANAGER_TEST_SOURCE")
	if source == "" {
		t.Skip("supply a local application and toolchain")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := Checkout{Root: source, Branch: os.Getenv("MANAGER_TEST_BRANCH"), Go: runtime.GOROOT(), Modules: os.Getenv("GOMODCACHE"), Node: os.Getenv("MANAGER_TEST_NODE"), Dependencies: os.Getenv("MANAGER_TEST_DEPS")}
	var s Session
	defer s.Close()
	c := Config{Persist: true, Checkout: d}.Bind(tmp, [32]byte{3})
	out, err := s.develop(t.Context(), c, os.Getenv("MANAGER_TEST_SCRIPT"))
	if err != nil || !strings.HasPrefix(out, "exit=0\n") {
		t.Fatal(out, err)
	}
	t.Log(out)
	if os.Getenv("MANAGER_TEST_CANDIDATE") == "1" {
		s.Close()
		change, err := c.Capture(t.Context())
		if err != nil || len(change.ID) != 64 {
			t.Fatal("candidate capture", err)
		}
		if id, status := c.Review("fixture").Check(t.Context(), change); status != "passed" || len(id) != 40 {
			t.Fatal("candidate verification", status)
		}
	}
}
