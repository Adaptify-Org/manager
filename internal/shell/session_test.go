package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"manager/internal/services"
)

// Invalid input and an unbound engine fail before invoking any host command.
// Verifies: F1.19.
func TestClosedByDefault(t *testing.T) {
	var s Session
	defer s.Close()
	for _, in := range []string{"", " ", "echo a\x00b", strings.Repeat("x", services.RequestLimit+1), "exit 0"} {
		if _, err := s.Run(t.Context(), Config{}, in); err == nil {
			t.Fatal("accepted unbound shell")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &output{cancel: cancel, marker: true}
	if n, err := b.Write([]byte(".")); err != nil || n != 1 || b.marker || b.buf.Len() > 0 {
		t.Fatal("startup marker counted as output")
	}
	if _, err := b.Write(make([]byte, limit)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("x")); err == nil || ctx.Err() == nil || b.buf.Len() != limit {
		t.Fatal("output limit not enforced")
	}
}

// Calls take turns in the order they reach a session. A call whose context
// ends while it waits leaves at once with no turn, and the turn passes on
// to the next call in line.
// Verifies: F1.19.
func TestTurns(t *testing.T) {
	var s Session
	defer s.Close()
	first, err := s.Turn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	inLine := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			s.line.mu.Lock()
			k := len(s.line.waiting)
			s.line.mu.Unlock()
			if k == n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("calls in line", k, "want", n)
			}
		}
	}
	order := make(chan string, 3)
	take := func(ctx context.Context, name string) chan error {
		done := make(chan error, 1)
		go func() {
			release, err := s.Turn(ctx)
			if err == nil {
				order <- name
				release()
			}
			done <- err
		}()
		return done
	}
	ended := func(done chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("a call kept waiting")
			return nil
		}
	}
	a := take(t.Context(), "a")
	inLine(1)
	stopped, stop := context.WithCancel(t.Context())
	b := take(stopped, "b")
	inLine(2)
	c := take(t.Context(), "c")
	inLine(3)
	stop()
	if err := ended(b); !errors.Is(err, context.Canceled) {
		t.Fatal("a stopped call got a turn", err)
	}
	inLine(2)
	if len(order) != 0 {
		t.Fatal("a call ran while another held the turn")
	}
	first()
	if ended(a) != nil || ended(c) != nil || <-order != "a" || <-order != "c" {
		t.Fatal("calls ran out of order")
	}
	if _, err := s.Turn(stopped); err == nil {
		t.Fatal("a stopped call took a free turn")
	}
	release, err := s.Turn(t.Context())
	if err != nil {
		t.Fatal("the turn was not handed back", err)
	}
	release()
}

// A container command past the limit is stopped there, as before, with
// only the part that fit kept, so its session closes.
// Verifies: F1.19.
func TestContainerOutputLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &output{cancel: cancel, marker: true}
	b.Write([]byte(".head "))
	if _, err := b.Write([]byte(strings.Repeat("x", 4*limit))); err == nil || !b.cut || ctx.Err() == nil ||
		b.buf.Len() != limit || len(b.tail) != 0 || b.size != 0 || !strings.HasPrefix(b.buf.String(), "head x") {
		t.Fatal("container output not stopped at the limit")
	}
}

// lines splits output into lines as sed counts them, an unfinished last
// line included.
func lines(s string) []string {
	all := strings.SplitAfter(s, "\n")
	if all[len(all)-1] == "" {
		all = all[:len(all)-1]
	}
	return all
}

func unsaved(n int, lines string) string {
	return fmt.Sprintf("[Full output not saved: %d bytes, %s. Narrow the command, or send its output to a file and read parts of it.]", n, lines)
}

var marker = regexp.MustCompile(`\[lines? (\d+)(?:-(\d+))?, (\d+) bytes omitted\]\n`)

// shortened checks an answer for output past the limit against all of the
// output: its status, head and tail lines, and a marker naming the lines
// and bytes between them as sed counts them. It returns the first and last
// line left out and the closing notes.
func shortened(t *testing.T, got, status, whole string) (int, int, string) {
	t.Helper()
	m := marker.FindStringSubmatchIndex(got)
	notes := strings.LastIndex(got, "\n[Full output") + 1
	if len(got) > limit || !strings.HasPrefix(got, status) || m == nil || notes < m[1] {
		t.Fatalf("%d %q", len(got), got[max(0, len(got)-300):])
	}
	first, _ := strconv.Atoi(got[m[2]:m[3]])
	last := first
	if m[4] >= 0 {
		last, _ = strconv.Atoi(got[m[4]:m[5]])
	}
	size, _ := strconv.Atoi(got[m[6]:m[7]])
	all := lines(whole)
	head, tail := got[len(status):m[0]], got[m[1]:notes]
	left := strings.Join(all[first-1:last], "")
	if first < 2 || last > len(all)-1 || last < first || head != strings.Join(all[:first-1], "") ||
		tail != strings.Join(all[last:], "") && tail != strings.Join(all[last:], "")+"\n" || size != len(left) {
		t.Fatalf("lines %d-%d, %d bytes: head %q, tail %q", first, last, size, head[max(0, len(head)-40):], tail[:min(40, len(tail))])
	}
	return first, last, got[notes:]
}

var example = regexp.MustCompile(`^\[Full output: (/.+?), (\d+) bytes, (\d+ lines?), kept until your next task\. Read parts of it, for example: sed -n '(\d+),(\d+)p' ('.+')\]`)

// fileNote checks a closing note that names the file: its path, the real
// sizes and an example that reads from the first line left out, and returns
// the example's last line.
func fileNote(t *testing.T, notes, path string, size int, lines string, first, last int, stop string) int {
	t.Helper()
	m := example.FindStringSubmatch(notes)
	if stop != "" {
		stop = "\n" + stop
	}
	if m == nil || m[1] != path || m[2] != strconv.Itoa(size) || m[3] != lines || m[4] != strconv.Itoa(first) || m[6] != quote(path) || notes != m[0]+stop {
		t.Fatalf("%q", notes)
	}
	end, _ := strconv.Atoi(m[5])
	if end < first || end > last {
		t.Fatal("example outside the lines left out", first, end, last)
	}
	return end
}

// Output within the limit answers as before. Past it, a development
// command runs on and answers with its real status, the head and the tail
// of its output, a marker in sed's line numbers and its real sizes, within
// the limit. Its own deadline or output past outputCap stops it with
// exit=stopped and a closing note. A parent's stop, a shell that never
// started or a command that could not run answers nothing.
// Verifies: F1.21.
func TestDevelopmentOutput(t *testing.T) {
	parent, stop := context.WithCancel(t.Context())
	defer stop()
	run := func(chunks ...string) *output {
		ctx, cancel := context.WithCancel(parent)
		t.Cleanup(cancel)
		b := &output{cancel: cancel, marker: true, keep: true}
		b.Write([]byte("."))
		for _, chunk := range chunks {
			if n, err := b.Write([]byte(chunk)); err != nil || n != len(chunk) || ctx.Err() != nil {
				t.Fatal("stopped a development command past the limit", err)
			}
		}
		return b
	}
	// Output that ends at the limit is whole.
	whole := strings.Repeat("y", limit)
	if got, ok := run(whole).result(nil, parent, parent, 0, time.Minute); !ok || got != "exit=0\n"+whole {
		t.Fatal(len(got))
	}
	// Many lines, in several writes, keep the real exit status.
	var text strings.Builder
	for i := 1; i <= 4210; i++ {
		fmt.Fprintf(&text, "line %d of the output\n", i)
	}
	whole = text.String()
	b := run(whole[:5000], whole[5000:40000], whole[40000:])
	if b.buf.Len() != limit || len(b.tail) > 2*limit {
		t.Fatal("held more than a bounded head and tail", b.buf.Len(), len(b.tail))
	}
	got, ok := b.result(&exec.ExitError{}, parent, parent, 3, time.Minute)
	if first, _, notes := shortened(t, got, "exit=3\n", whole); !ok || first < 100 || notes != unsaved(len(whole), "4210 lines") {
		t.Fatal("head too short", first)
	}
	// An unfinished last line counts as a line.
	whole = strings.TrimSuffix(whole, "\n")
	got, _ = run(whole).result(nil, parent, parent, 0, time.Minute)
	if _, _, notes := shortened(t, got, "exit=0\n", whole); notes != unsaved(len(whole), "4210 lines") {
		t.Fatal(notes)
	}
	// One long line is cut at whole characters.
	whole = strings.Repeat("é", limit)
	got, _ = run(whole).result(nil, parent, parent, 0, time.Minute)
	if len(got) > limit || !utf8.ValidString(got) || strings.Contains(got, "?") ||
		!strings.HasPrefix(got, "exit=0\néé") || !strings.Contains(got, "é\n[line 1, ") ||
		!strings.Contains(got, " bytes omitted]\néé") || !strings.HasSuffix(got, "é\n"+unsaved(len(whole), "1 line")) {
		t.Fatal(got[:40], got[len(got)-200:])
	}
	// The command's own deadline, while the parent holds, with output
	// within and past the limit.
	deadline, cancel := context.WithTimeout(parent, time.Nanosecond)
	defer cancel()
	<-deadline.Done()
	note := "[Manager stopped this command at its 90-second deadline. Run it again with a larger timeout_seconds, up to the time your task has left, or split it into shorter commands.]"
	if got, ok := run("early").result(&exec.ExitError{}, deadline, parent, -1, 90*time.Second); !ok || got != "exit=stopped\nearly\n"+note {
		t.Fatal(got)
	}
	whole = text.String()
	got, ok = run(whole).result(&exec.ExitError{}, deadline, parent, -1, 90*time.Second)
	if !ok {
		t.Fatal("no answer at the deadline")
	}
	if _, _, notes := shortened(t, got, "exit=stopped\n", whole); notes != unsaved(len(whole), "4210 lines")+"\n"+note {
		t.Fatal(notes)
	}
	// Output past outputCap is only counted: the command runs on.
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	b = &output{cancel: cancel, keep: true}
	chunk := []byte(strings.Repeat("z", 1<<20-1) + "\n")
	for b.size <= outputCap {
		if _, err := b.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if ctx.Err() != nil || b.size != outputCap+len(chunk) {
		t.Fatal("output past outputCap stopped the command", b.size)
	}
	got, ok = b.result(nil, ctx, parent, 0, time.Minute)
	if !ok || !strings.HasPrefix(got, "exit=0\nzzz") || len(got) > limit ||
		!strings.HasSuffix(got, unsaved(outputCap+len(chunk), "9 lines")) {
		t.Fatal(got[len(got)-300:])
	}
	if _, ok := (&output{cancel: cancel, marker: true, keep: true}).result(nil, parent, parent, 0, time.Minute); ok {
		t.Fatal("answered for a shell that never started")
	}
	if _, ok := (&output{cancel: cancel, keep: true}).result(unavailable, parent, parent, 0, time.Minute); ok {
		t.Fatal("answered for a command that could not run")
	}
	// A parent's stop fails, even past the limit.
	b = run(whole)
	stop()
	if got, ok := b.result(context.Canceled, parent, parent, -1, time.Minute); ok || got != "" {
		t.Fatal("answered a parent's stop")
	}
}

// Output past the limit is saved whole to a new private file named in the
// answer. A folder or file Manager cannot make its own, a write that
// fails, or a folder of full output at its bound leaves the output unsaved
// and the answer whole otherwise.
// Verifies: F1.21.
func TestOutputFile(t *testing.T) {
	dir := t.TempDir()
	var text strings.Builder
	for i := 1; i <= 3000; i++ {
		fmt.Fprintf(&text, "line %d\n", i)
	}
	whole := text.String()
	write := func(path string, chunks ...string) *output {
		t.Helper()
		_, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		b := &output{cancel: cancel, keep: true, path: path}
		for _, chunk := range chunks {
			if _, err := b.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
		}
		return b
	}
	answer := func(b *output) string {
		t.Helper()
		got, ok := b.result(nil, t.Context(), t.Context(), 0, time.Minute)
		if !ok {
			t.Fatal("no answer")
		}
		return got
	}
	path := filepath.Join(dir, "out", "1.txt")
	first, last, notes := shortened(t, answer(write(path, whole[:100], whole[100:20000], whole[20000:])), "exit=0\n", whole)
	fileNote(t, notes, path, len(whole), "3000 lines", first, last, "")
	data, err := os.ReadFile(path)
	folder, _ := os.Lstat(filepath.Dir(path))
	info, _ := os.Lstat(path)
	if err != nil || string(data) != whole || folder.Mode().Perm() != 0700 || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatal("file not saved privately", err)
	}
	// Output within the limit makes no file.
	if got := answer(write(filepath.Join(dir, "out", "2.txt"), "short\n")); got != "exit=0\nshort\n" {
		t.Fatal(got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "out", "2.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("saved output within the limit")
	}
	// A taken name, a link, a folder that cannot be made and one that is not
	// private each leave the output unsaved.
	link, open := filepath.Join(dir, "out", "link.txt"), filepath.Join(dir, "open")
	if os.Symlink(filepath.Join(dir, "target"), link) != nil || os.Mkdir(open, 0755) != nil {
		t.Fatal("fixture")
	}
	for _, path := range []string{path, link, filepath.Join(dir, "missing", "out", "1.txt"), filepath.Join(open, "1.txt")} {
		if _, _, notes := shortened(t, answer(write(path, whole)), "exit=0\n", whole); notes != unsaved(len(whole), "3000 lines") {
			t.Fatal(path, notes)
		}
	}
	for _, path := range []string{filepath.Join(dir, "target"), filepath.Join(open, "1.txt")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("wrote through a link or into a shared folder", path)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != whole {
		t.Fatal("overwrote a file")
	}
	// A write that fails removes the file, and the command runs on.
	path = filepath.Join(dir, "out", "3.txt")
	b := write(path, whole[:20000])
	b.file.Close()
	if _, err := b.Write([]byte(whole[20000:])); err != nil || b.file != nil || !b.lost {
		t.Fatal("kept a file that failed", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left a partial file")
	}
	if _, _, notes := shortened(t, answer(b), "exit=0\n", whole); notes != unsaved(len(whole), "3000 lines") {
		t.Fatal(notes)
	}
	// Past outputCap the file stops taking output and the command runs on.
	// The answer says how much the file holds and how much it left out.
	path = filepath.Join(dir, "out", "4.txt")
	b = write(path, "a\n")
	chunk := []byte(strings.Repeat("z", 1<<20-1) + "\n")
	for b.size < outputCap {
		if _, err := b.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	// The file ends inside the last line, which it counts.
	if !b.capped || b.filed != 9 {
		t.Fatal("output cap not kept", b.filed)
	}
	got, ok := b.result(nil, t.Context(), t.Context(), 0, time.Minute)
	held := fmt.Sprintf("[Full output: %d bytes, 9 lines. Its first %d bytes, 9 lines, are in %s, kept until your next task; the other 2 bytes were not saved. Read parts of it, for example: sed -n '", outputCap+2, outputCap, path)
	if info, err := os.Lstat(path); err != nil || info.Size() != outputCap || !ok || !strings.HasPrefix(got, "exit=0\na\nzzz") ||
		!strings.Contains(got, held) || !strings.HasSuffix(got, " "+quote(path)+"]") || len(got) > limit {
		t.Fatal(err, got[max(0, len(got)-400):])
	}
	// A copy's files of full output stay within outputFolder: a new file
	// starts only while a whole one fits. Past that the output is not
	// saved, the answer says why, and the command runs on.
	full := filepath.Join(dir, "full")
	if os.Mkdir(full, 0700) != nil {
		t.Fatal("fixture")
	}
	earlier := filepath.Join(full, "earlier.txt")
	for size, saved := range map[int64]bool{outputFolder - outputCap: true, outputFolder - outputCap + 1: false} {
		if err := os.WriteFile(earlier, nil, 0600); err != nil || os.Truncate(earlier, size) != nil {
			t.Fatal("fixture", err)
		}
		path := filepath.Join(full, fmt.Sprint(size, ".txt"))
		b := write(path, whole)
		_, _, notes := shortened(t, answer(b), "exit=0\n", whole)
		_, err := os.Lstat(path)
		if saved {
			if err != nil || b.full {
				t.Fatal("refused a file that fits", err)
			}
			os.Remove(path)
			continue
		}
		if want := fmt.Sprintf("[Full output not saved: %d bytes, 3000 lines. This run's files of full output already hold the 1 GiB a copy keeps until your next task. Narrow the command, or send its output to a file and read parts of it.]", len(whole)); notes != want || !errors.Is(err, os.ErrNotExist) {
			t.Fatal("saved past the folder's bound", notes, err)
		}
	}
}

// An explicitly selected local Docker engine exercises real filesystem,
// process and network boundaries without requiring a model login.
// Verifies: F1.19, S1.19.1.
func TestLocalContainer(t *testing.T) {
	c := Config{Executable: os.Getenv("MANAGER_TEST_DOCKER"), Socket: os.Getenv("MANAGER_TEST_SOCKET"), Image: os.Getenv("MANAGER_TEST_IMAGE")}
	if c.Equal(Config{}) {
		t.Skip("set MANAGER_TEST_DOCKER, MANAGER_TEST_SOCKET and MANAGER_TEST_IMAGE for a local Linux image")
	}
	if !c.Valid() {
		t.Fatal("invalid Docker test configuration")
	}
	var s, other Session
	defer s.Close()
	defer other.Close()
	run := func(session *Session, script, want string) {
		t.Helper()
		got, err := session.Run(t.Context(), c, script)
		if err != nil || got != want {
			t.Fatalf("got %q, %v, want %q", got, err, want)
		}
	}
	run(&s, `set -e
test "$(id -u)" = 65534
test "$PWD" = /work
test ! -e /var/run/docker.sock
test ! -e /workspace
test ! -w /etc
test -z "$CODEX_HOME$ANTHROPIC_API_KEY$DOCKER_HOST"
test "$(ls /sys/class/net)" = lo
grep -q '^CapEff:[[:space:]]*0000000000000000' /proc/self/status
grep -q '^NoNewPrivs:[[:space:]]*1' /proc/self/status
printf remembered >note`, "exit=0\n")
	run(&s, "cat note; exit 7", "exit=7\nremembered")
	run(&other, "test ! -e note", "exit=0\n")
	// A new tool can appear during the session. Publishing it does not run
	// it, and its user and permissions come from the shell that invokes it.
	publish := s.docker(t.Context(), "exec", "--user", "65533:65533", s.name,
		"/bin/sh", "-ec", `mkdir /tmp/plan
printf '%s\n' '#!/bin/sh' 'id -u' > /tmp/plan/layout
chmod 0555 /tmp/plan/layout`)
	if out, err := publish.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	run(&s, "/tmp/plan/layout", "exit=0\n65534\n")
	run(&s, `set -e
printf '%s\n' '#!/bin/sh' 'echo called >marker' > local-tool
chmod 0600 local-tool
if ./local-tool 2>/dev/null; then exit 1; fi
test ! -e marker
chmod 0700 local-tool
./local-tool
cat marker`, "exit=0\ncalled\n")
	run(&other, "test ! -e /tmp/plan/layout && test ! -e local-tool", "exit=0\n")
	if _, err := s.Run(t.Context(), c, "head -c 17000 /dev/zero"); err == nil {
		t.Fatal("accepted oversized result")
	}
	if _, err := s.Run(t.Context(), c, "echo again"); err == nil {
		t.Fatal("reopened after overflow")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if _, err := other.Run(ctx, c, "sleep 10"); err == nil {
		t.Fatal("ignored cancellation")
	}
}

// The application's output_bytes sets how much of a command's output an
// answer shows, start and end with the rest in its file, in place of the
// default.
// Verifies: F1.21.
func TestShownOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &output{cancel: cancel, keep: true, shown: 2048}
	text := strings.Repeat("line of output\n", 1000)
	if _, err := b.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	got, ok := b.result(nil, ctx, t.Context(), 0, developDeadline)
	if !ok || len(got) > 2048 || !strings.HasPrefix(got, "exit=0\nline of output\n") || !strings.Contains(got, "omitted]") {
		t.Fatal(len(got), got)
	}
	whole := &output{cancel: cancel, keep: true, shown: 64 << 10}
	if _, err := whole.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if got, ok := whole.result(nil, ctx, t.Context(), 0, developDeadline); !ok || got != "exit=0\n"+text {
		t.Fatal("cut output within the shown size")
	}
}
