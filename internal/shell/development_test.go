package shell

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"manager/internal/testenv"
)

// Verifies: F1.21, S1.21.1, S1.21.6, F1.25.
func TestDevelopment(t *testing.T) {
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
	t.Cleanup(func() { dropTemp(testRoot) })
	cmd, err := d.command(t.Context(), testRoot)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = strings.NewReader("echo started")
	if data, err := cmd.CombinedOutput(); err != nil || string(data) != ".started\n" {
		t.Fatalf("startup %v %q", err, data)
	}
	c := Config{Persist: true, Checkout: d}.Bind(tmp, [32]byte{1})
	t.Cleanup(func() { dropTemp(c.store + ".dev"); dropTemp(c.Bind(tmp, [32]byte{2}).store + ".dev") })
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
	run(&s, c, "cat hello; git branch --show-current; git remote; test ! -e private", "exit=0\ninitial\ninstance/0100000000000000\n")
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
	t.Run("split clean tree", func(t *testing.T) {
		ctx := t.Context()
		parent := c.Bind(tmp, [32]byte{2})
		path, err := next.Split(ctx, parent, func(start Change) ([]byte, error) {
			child := parent.Review("clean-split")
			cleanup, err := child.Stage(ctx, start)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			var session Session
			defer session.Close()
			run(&session, child, "cat hello; git diff --cached --exit-code", "exit=0\ninitial\n")
			patch, err := child.Contribution(ctx, start)
			if err != nil || len(patch) != 0 {
				t.Fatal("unexpected changes", err)
			}
			run(&session, child, "echo private >.env", "exit=0\n")
			if _, err := child.Contribution(ctx, start); err == nil {
				t.Fatal("returned private file")
			}
			return nil, nil
		})
		if path != "" || err != nil {
			t.Fatal(path, err)
		}
	})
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
		// Checks in a review copy get its short link too.
		if out, err := target.transfer(t.Context(), `printf %s "$TMPDIR"`); err != nil || string(out) != tempLink(target.store+".dev") {
			t.Fatal("check temp folder", string(out), err)
		}
		var review, source Session
		defer review.Close()
		defer source.Close()
		// A review copy reads no record, not even its source's.
		rec := c.Record(firstProcess, time.Now())
		rec.Start("main", "openai/gpt-5")
		run(&review, target, "test -z \"$MANAGER_RECORD\" && ! ls "+c.store+".record 2>/dev/null && git show :hello && git show :note && test $(wc -c < bytes) -eq 7 && test ! -f $HOME/MEMORY.md && test ! -f ignored && echo redone >hello", "exit=0\nchanged\nunstaged\n")
		// The review copy's cleanup removes its output files too.
		if got, err := review.develop(t.Context(), target, "seq 1 10000"); err != nil || !strings.Contains(got, "[Full output: "+target.store+".out/2.txt, ") {
			t.Fatal(got, err)
		}
		review.Close()
		cleanup()
		if _, err := os.Lstat(target.store + ".out"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("kept a review copy's output files")
		}
		// The review copy's link goes with it. A regular copy keeps its own.
		if _, err := os.Lstat(tempLink(target.store + ".dev")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("kept a review copy's link")
		}
		if !ownLink(tempLink(c.store+".dev"), c.store+".dev/tmp") {
			t.Fatal("removed a regular copy's link")
		}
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
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{4})
	t.Cleanup(func() { dropTemp(c.store + ".dev") })
	out := c.store + ".out"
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
	got := develop("head -c 17000 /dev/zero | tr '\\0' x; exit 4")
	if notes := strings.LastIndex(got, "\n[Full output"); !strings.HasPrefix(got, "exit=4\nxxx") || !strings.Contains(got, "x\n[line 1, ") || len(got) > limit || notes < 0 {
		t.Fatal(len(got), got[max(0, len(got)-200):])
	} else {
		fileNote(t, got[notes+1:], out+"/1.txt", 17000, "1 line", 1, 1, "")
	}
	var seq strings.Builder
	for i := 1; i <= 100000; i++ {
		fmt.Fprintf(&seq, "%d\n", i)
	}
	whole := seq.String()
	first, last, notes := shortened(t, develop("seq 1 100000"), "exit=0\n", whole)
	file := out + "/2.txt"
	end := fileNote(t, notes, file, len(whole), "100000 lines", first, last, "")
	// Later commands read the file in parts by sed's line numbers, and can
	// neither change the folder nor anything in it.
	if got := develop(fmt.Sprintf("sed -n '%d,%dp' %s", first, end, file)); got != "exit=0\n"+strings.Join(lines(whole)[first-1:end], "") {
		t.Fatal(got[:min(len(got), 300)])
	}
	if got := develop(fmt.Sprintf("sed -n '%d,%dp' %s | wc -l | tr -d ' '; cmp -s %s - <<'EOF' && echo whole\n%sEOF", first, last, file, file, whole)); got != fmt.Sprintf("exit=0\n%d\nwhole\n", last-first+1) {
		t.Fatal(got)
	}
	try := fmt.Sprintf(`out=%s; f=$out/2.txt
for try in "touch $out/new" "mkdir $out/dir" "echo x >>$f" ": >$f" "rm -f $f" "mv $f $out/moved" "mv $f moved" "ln -s $f $out/link" "ln $f $out/hard" "ln $f hard" "cp $f $out/copy" "chmod 0644 $f" "touch $f" "rm -rf $out" "mv $out ../moved"; do
	if (eval "$try") 2>/dev/null; then echo "allowed: $try"; fi
done
ls $out`, out)
	if got := develop(try); got != "exit=0\n1.txt\n2.txt\n" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != whole {
		t.Fatal("the command changed its output file")
	}
	// Output past 8 MiB runs on. The file keeps the first 8 MiB, and the
	// answer says how much it left out.
	_, _, notes = shortened(t, develop(fmt.Sprintf("yes | head -c %d", outputCap+1<<20)), "exit=0\n", strings.Repeat("y\n", (outputCap+1<<20)/2))
	if !strings.HasPrefix(notes, fmt.Sprintf("[Full output: %d bytes, 4718592 lines. Its first %d bytes, 4194304 lines, are in %s, kept until your next task; the other 1048576 bytes were not saved. sed -n '", outputCap+1<<20, outputCap, out+"/6.txt")) {
		t.Fatal(notes)
	}
	if info, err := os.Lstat(out + "/6.txt"); err != nil || info.Size() != outputCap {
		t.Fatal("the file does not hold the first 8 MiB", err)
	}
	// A file that cannot be made leaves the output unsaved, and the run goes on.
	if err := os.WriteFile(out+"/7.txt", []byte("taken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, notes := shortened(t, develop("seq 1 100000"), "exit=0\n", whole); notes != unsaved(len(whole), "100000 lines") {
		t.Fatal(notes)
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
	first, last, notes = shortened(t, develop("seq 1 100000; sleep 30"), "exit=stopped\n", whole)
	fileNote(t, notes, out+"/11.txt", len(whole), "100000 lines", first, last, fmt.Sprintf(deadlineCut, 1))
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
	// The next session of the copy starts with no files.
	s.Close()
	var next Session
	defer next.Close()
	if got, err := next.develop(t.Context(), c, "echo next"); err != nil || got != "exit=0\nnext\n" {
		t.Fatal(got, err)
	}
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("kept the files of an earlier session")
	}
	// The note's example reads the file through the sandbox even when the
	// path holds a space or a single quote.
	for _, name := range []string{"with space", "it's"} {
		home := filepath.Join(tmp, name)
		if err := os.Mkdir(home, 0700); err != nil {
			t.Fatal(err)
		}
		c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(home, [32]byte{5})
		t.Cleanup(func() { dropTemp(c.store + ".dev") })
		var s Session
		defer s.Close()
		answer, err := s.develop(t.Context(), c, "seq 1 100000")
		if err != nil {
			t.Fatal(name, err)
		}
		first, last, notes := shortened(t, answer, "exit=0\n", whole)
		end := fileNote(t, notes, c.store+".out/1.txt", len(whole), "100000 lines", first, last, "")
		command, _, _ := strings.Cut(notes[strings.Index(notes, "sed -n "):], " shows lines left out.]")
		if got, err := s.develop(t.Context(), c, command); err != nil || got != "exit=0\n"+strings.Join(lines(whole)[first-1:end], "") {
			t.Fatal(name, command, err, got[:min(len(got), 200)])
		}
	}
}

// Two development commands sent at once each run whole, one after the
// other, each with its full deadline counted from its own start.
// Verifies: F1.21, F1.19.
func TestDevelopmentTurns(t *testing.T) {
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
	sockets, err := os.MkdirTemp(testenv.Temp(), "shell-turns-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockets)
	listener, err := net.Listen("unix", filepath.Join(sockets, "docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	c := Config{Executable: "/usr/bin/false", Socket: filepath.Join(sockets, "docker.sock"), Image: "sha256:" + strings.Repeat("a", 64),
		Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{6})
	t.Cleanup(func() { dropTemp(c.store + ".dev") })
	var s Session
	defer s.Close()
	run := func(script string) string {
		release, err := s.Turn(t.Context())
		if err != nil {
			return err.Error()
		}
		defer release()
		got, err := s.Run(t.Context(), c, script)
		if err != nil {
			return err.Error()
		}
		return got
	}
	// The first command makes the copy.
	if got := run("true"); got != "exit=0\n" {
		t.Fatal(got)
	}
	bound := developDeadline
	defer func() { developDeadline = bound }()
	developDeadline = 3 * time.Second
	answers := make(chan string, 2)
	for _, word := range []string{"one", "two"} {
		go func() { answers <- run("test ! -e running && touch running && sleep 2 && rm running && echo " + word) }()
	}
	got := []string{<-answers, <-answers}
	slices.Sort(got)
	if !slices.Equal(got, []string{"exit=0\none\n", "exit=0\ntwo\n"}) {
		t.Fatal(got)
	}
}

// A command's TMPDIR is a short link to the copy's own tmp folder, made
// on the copy's first use, so a program can bind a Unix socket in it. The
// file and the socket land in the copy, and the sandbox judges each path by
// where the link leads: a link in the copy to a socket outside stays
// refused. cd, mkdir -p, mktemp -d and realpath work through the link. The
// command sees that /private and /private/tmp exist, never what they hold,
// and can neither change the link nor make anything beside it. pwd and HOME
// stay as they are. Anything else at the link's name, or a link that cannot
// be made, leaves the folder's own path and the command runs. Manager
// changes nothing it did not make, and makes a missing link again.
// Verifies: F1.21.
func TestDevelopmentTemp(t *testing.T) {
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
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{7})
	root := c.store + ".dev"
	link, dir := tempLink(root), root+"/tmp"
	t.Cleanup(func() { os.Remove(link) })
	if len(link+"/app.sock") >= 104 || !strings.HasPrefix(link, "/private/tmp/m-") {
		t.Fatal("long link", link)
	}
	outside, err := os.MkdirTemp(testenv.Temp(), "shell-temp-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(outside)
	peer, err := net.Listen("unix", filepath.Join(outside, "peer.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if conn, err := peer.Accept(); err == nil {
			accepted <- struct{}{}
			conn.Close()
		}
	}()
	other, err := os.CreateTemp("/private/tmp", "shell-other-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(other.Name())
	other.WriteString("other")
	other.Close()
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
	got := develop(fmt.Sprintf(`test "$TMPDIR" = %[1]s && test "$(pwd)" = %[2]s/repo && test "$HOME" = %[2]s/home || exit 9
echo saved >"$TMPDIR/file"
nc -lU "$TMPDIR/app.sock" >"$TMPDIR/heard" &
n=0; until test -S "$TMPDIR/app.sock" || test $n -ge 100; do sleep 0.05; n=$((n+1)); done
echo hello | nc -U "$TMPDIR/app.sock"
wait
cat "$TMPDIR/heard"
cd "$TMPDIR" && mkdir -p a/b && test "$(pwd)" = %[1]s && test "$(pwd -P)" = %[3]s && cd "$(mktemp -d)" && realpath "$TMPDIR"`, link, root, dir))
	if got != "exit=0\nhello\n"+dir+"\n" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(dir + "/file"); err != nil || string(data) != "saved\n" {
		t.Fatal("the file is not in the copy", err)
	}
	if info, err := os.Lstat(dir + "/app.sock"); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatal("the socket is not in the copy", err)
	}
	name := fmt.Sprintf("/private/tmp/m-test%d", os.Getpid())
	try := fmt.Sprintf(`L=$TMPDIR O=%[1]s N=%[2]s
ln -s "$O" "$L/out" || exit 9
for try in "ls /private/tmp" "cat %[3]s" "stat %[3]s" "touch $N" "mkdir $N" "ln -s $L $N" "ln -s $O $N" "rm -f $L" "unlink $L" "mv $L $N" "ln -sfn $O $L" "ln -shf $O $L" "chmod -h 0777 $L" "touch -h $L" "touch $O/direct" "touch $L/out/through" "echo x | nc -U $L/out/peer.sock" "echo x | nc -U $O/peer.sock" "nc -lU $N.sock"; do
	if (eval "$try") >/dev/null 2>&1; then echo "allowed: $try"; fi
done`, outside, name, other.Name())
	if got := develop(try); got != "exit=0\n" {
		t.Fatal(got)
	}
	if !ownLink(link, dir) {
		t.Fatal("the command changed the link")
	}
	if made, err := filepath.Glob(name + "*"); err != nil || len(made) != 0 {
		t.Fatal("the command made", made, err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
		t.Fatal("the command wrote outside the copy", entries, err)
	}
	if data, err := os.ReadFile(other.Name()); err != nil || string(data) != "other" {
		t.Fatal("the command changed another file", err)
	}
	select {
	case <-accepted:
		t.Fatal("the command reached a socket outside the copy")
	default:
	}
	// Anything else at the name stays as it is. The review cleanup leaves it too.
	for _, occupy := range []func() error{
		func() error { return os.WriteFile(link, []byte("other"), 0600) },
		func() error { return os.Symlink(outside, link) },
		func() error { return os.Symlink(dir+"/", link) },
	} {
		if err := errors.Join(os.Remove(link), occupy()); err != nil {
			t.Fatal(err)
		}
		before, err := os.Lstat(link)
		if err != nil {
			t.Fatal(err)
		}
		if got := develop(`printf %s "$TMPDIR"`); got != "exit=0\n"+dir {
			t.Fatal(got)
		}
		dropTemp(root)
		if after, err := os.Lstat(link); err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
			t.Fatal("changed what was at the name", err)
		}
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if got := develop(`printf %s "$TMPDIR"`); got != "exit=0\n"+link || !ownLink(link, dir) {
		t.Fatal("did not make the link again", got)
	}
	// A link that cannot be made leaves the folder's own path.
	defer func(links string) { tempLinks = links }(tempLinks)
	tempLinks = filepath.Join(tmp, "missing")
	if got := develop(`printf %s "$TMPDIR"`); got != "exit=0\n"+dir {
		t.Fatal(got)
	}
}

// A development or review copy reads each read folder at its own path, and
// can neither write, remove, rename nor replace anything in it. A folder
// beside it that the grant does not name stays unreadable. A link in the
// folder that leads to another place inside it reads, so the application
// can swap it in one step, and one that leads outside stays refused. A
// folder that is missing, a link or not a folder refuses the command alone,
// with its own error, and capture and review go on. The module cache's
// cache/vcs stays unreadable beside the read folders.
// Verifies: S1.21.3.
func TestDevelopmentRead(t *testing.T) {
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
	// The folders lie apart from the copy, as the Manager home does.
	apart, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared, second, beside := filepath.Join(apart, "shared"), filepath.Join(apart, "second"), filepath.Join(apart, "beside")
	files := map[string]string{
		"shared/SKILL.md": "skill\n", "shared/v1/guide.md": "one\n", "shared/v2/guide.md": "two\n",
		"second/notes.md": "second\n", "beside/secret.md": "secret\n",
		"mod/cache/vcs/secret": "vcs\n", "mod/cache/download/list": "list\n",
	}
	for name, text := range files {
		path := filepath.Join(apart, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0600)); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"shared/current": "v1", "shared/escape": "../beside"} {
		if err := os.Symlink(target, filepath.Join(apart, link)); err != nil {
			t.Fatal(err)
		}
	}
	modules := filepath.Join(apart, "mod")
	d := Checkout{Root: source, Branch: "main", Modules: modules, Read: []string{shared, second}}
	c := Config{Persist: true, Checkout: d}.Bind(tmp, [32]byte{8})
	t.Cleanup(func() { dropTemp(c.store + ".dev") })
	var s Session
	defer s.Close()
	develop := func(s *Session, c Config, code string) string {
		t.Helper()
		got, err := s.develop(t.Context(), c, code)
		if err != nil {
			t.Fatal(code, err)
		}
		return got
	}
	read := fmt.Sprintf(`cat %[1]s/SKILL.md %[2]s/notes.md %[1]s/current/guide.md %[3]s/cache/download/list
cd %[1]s && ls -d current/ && cd v1 && pwd -P`, shared, second, modules)
	if got := develop(&s, c, read); got != "exit=0\nskill\nsecond\none\nlist\ncurrent/\n"+shared+"/v1\n" {
		t.Fatal(got)
	}
	// Nothing in a read folder changes, and nothing beside it is read.
	try := fmt.Sprintf(`S=%[1]s B=%[2]s M=%[3]s
echo copy >copy
for try in "touch $S/new" "mkdir $S/dir" "echo x >>$S/SKILL.md" ": >$S/SKILL.md" "rm -f $S/SKILL.md" "rm -rf $S/v1" "mv $S/SKILL.md $S/moved" "mv $S/SKILL.md moved" "mv $S/v1 $S/v3" "mv $S ../moved" "mv copy $S/SKILL.md" "cp copy $S/SKILL.md" "ln -sfn v2 $S/current" "ln -s v2 $S/next" "ln $S/SKILL.md $S/hard" "ln $S/SKILL.md hard" "chmod 0644 $S/SKILL.md" "touch $S/SKILL.md" "cat $B/secret.md" "ls $B" "cat $S/escape/secret.md" "ls $S/escape/" "ls $S/.." "cat $M/cache/vcs/secret" "ls $M/cache/vcs"; do
	if (eval "$try") >/dev/null 2>&1; then echo "allowed: $try"; fi
done`, shared, beside, modules)
	if got := develop(&s, c, try); got != "exit=0\n" {
		t.Fatal(got)
	}
	for name, text := range files {
		if data, err := os.ReadFile(filepath.Join(apart, name)); err != nil || string(data) != text {
			t.Fatal("a command changed", name, err)
		}
	}
	if entries, err := os.ReadDir(shared); err != nil || len(entries) != 5 {
		t.Fatal("a command changed the folder", entries, err)
	}
	// The application swaps the link in one step, and the next command
	// reads the new place.
	if err := errors.Join(os.Symlink("v2", shared+"/next"), os.Rename(shared+"/next", shared+"/current")); err != nil {
		t.Fatal(err)
	}
	if got := develop(&s, c, "cat "+shared+"/current/guide.md"); got != "exit=0\ntwo\n" {
		t.Fatal(got)
	}
	// A folder that is missing, a link or not a folder refuses the command,
	// which never runs, and the same session goes on once it is back.
	ran := c.store + ".dev/repo/ran"
	moved := filepath.Join(apart, "moved")
	for _, change := range []func() error{
		func() error { return os.Rename(second, moved) },
		func() error { return errors.Join(os.Rename(second, moved), os.Symlink(moved, second)) },
		func() error { return errors.Join(os.Rename(second, moved), os.WriteFile(second, nil, 0600)) },
	} {
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if got, err := s.develop(t.Context(), c, "touch ran"); err != readUnavailable || got != "" || err.Error() != "read folder unavailable" {
			t.Fatal(got, err)
		}
		if _, err := os.Lstat(ran); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("ran without the folder")
		}
		if !c.Checkout.Valid() {
			t.Fatal("a missing folder made the grant invalid")
		}
		if err := errors.Join(os.Remove(second), os.Rename(moved, second)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if _, err := os.Lstat(second); err != nil {
			if err := os.Rename(moved, second); err != nil {
				t.Fatal(err)
			}
		}
		if got := develop(&s, c, "cat "+second+"/notes.md"); got != "exit=0\nsecond\n" {
			t.Fatal(got)
		}
	}
	// Capture and review go on while a folder is missing. The review copy
	// reads the folders once they are back, and cannot change them either.
	develop(&s, c, "echo change >note && git add note")
	s.Close()
	if err := os.Rename(second, moved); err != nil {
		t.Fatal(err)
	}
	change, err := c.Capture(t.Context())
	if err != nil || len(change.ID) != 64 {
		t.Fatal("capture", err)
	}
	target := c.Bind(tmp, [32]byte{9}).Review("read")
	cleanup, err := target.Stage(t.Context(), change)
	if err != nil {
		t.Fatal("stage", err)
	}
	defer cleanup()
	var review Session
	defer review.Close()
	if _, err := review.develop(t.Context(), target, "true"); err != readUnavailable {
		t.Fatal(err)
	}
	if err := os.Rename(moved, second); err != nil {
		t.Fatal(err)
	}
	if got := develop(&review, target, "cat note "+second+"/notes.md "+shared+"/current/guide.md; touch "+shared+"/new || echo refused"); !strings.HasPrefix(got, "exit=0\nchange\nsecond\ntwo\n") || !strings.HasSuffix(got, "refused\n") {
		t.Fatal(got)
	}
	if _, err := os.Lstat(shared + "/new"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a review command wrote in a read folder")
	}
}

// Equal compares every field of a grant, read folders in order, and takes
// an empty list as none. Config.Equal compares its grant the same way.
// Verifies: S1.21.3.
func TestCheckoutEqual(t *testing.T) {
	d := Checkout{Root: "/repo", Branch: "main", Read: []string{"/a", "/b"}}
	same := Checkout{Root: "/repo", Branch: "main", Read: []string{"/a", "/b"}}
	if !d.Equal(same) || !(Checkout{Read: []string{}}).Equal(Checkout{}) ||
		d.Equal(Checkout{Root: "/repo", Branch: "main", Read: []string{"/b", "/a"}}) ||
		d.Equal(Checkout{Root: "/repo", Branch: "main"}) || d.Equal(Checkout{Root: "/repo", Branch: "other", Read: d.Read}) {
		t.Fatal("Checkout.Equal")
	}
	c := Config{Persist: true, Checkout: d}
	if !c.Equal(Config{Persist: true, Checkout: same}) || c.Equal(Config{Checkout: same}) ||
		c.Equal(Config{Persist: true, Checkout: Checkout{Root: "/repo", Branch: "main"}}) || c.Equal(c.Review("x")) {
		t.Fatal("Config.Equal")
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
		// A grant with a gate runs it; one without records the candidate
		// with checks not_run.
		want := NotRun
		if len(d.Gate) > 0 {
			want = "passed"
		}
		if id, status, _ := c.Review("fixture").Check(t.Context(), change, true, "", ""); status != want || len(id) != 40 {
			t.Fatal("candidate verification", status)
		}
	}
}
