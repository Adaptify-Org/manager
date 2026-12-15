package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Invalid input and an unbound engine fail before invoking any host command.
// Verifies: F1.19.
func TestClosedByDefault(t *testing.T) {
	var s Session
	defer s.Close()
	for _, in := range []string{"", " ", "echo a\x00b", strings.Repeat("x", limit+1), "exit 0"} {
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

func sizes(n int, lines string) string {
	return fmt.Sprintf("[Output: %d bytes, %s. Narrow the command, or send its output to a file and read parts of it.]", n, lines)
}

var marker = regexp.MustCompile(`\[lines? (\d+)(?:-(\d+))?, (\d+) bytes omitted\]\n`)

// shortened checks an answer for output past the limit against all of the
// output: its status, head and tail lines, a marker naming the lines and
// bytes between them as sed counts them, and the notes. It returns the
// first and last line left out.
func shortened(t *testing.T, got, status, whole, notes string) (int, int) {
	t.Helper()
	m := marker.FindStringSubmatchIndex(got)
	if len(got) > limit || !strings.HasPrefix(got, status) || !strings.HasSuffix(got, notes) || m == nil {
		t.Fatalf("%d %q", len(got), got[max(0, len(got)-300):])
	}
	first, _ := strconv.Atoi(got[m[2]:m[3]])
	last := first
	if m[4] >= 0 {
		last, _ = strconv.Atoi(got[m[4]:m[5]])
	}
	size, _ := strconv.Atoi(got[m[6]:m[7]])
	all := lines(whole)
	head, tail := got[len(status):m[0]], got[m[1]:len(got)-len(notes)]
	left := strings.Join(all[first-1:last], "")
	if first < 2 || last > len(all)-1 || last < first || head != strings.Join(all[:first-1], "") ||
		tail != strings.Join(all[last:], "") && tail != strings.Join(all[last:], "")+"\n" || size != len(left) {
		t.Fatalf("lines %d-%d, %d bytes: head %q, tail %q", first, last, size, head[max(0, len(head)-40):], tail[:min(40, len(tail))])
	}
	return first, last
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
	if first, _ := shortened(t, got, "exit=3\n", whole, sizes(len(whole), "4210 lines")); !ok || first < 100 {
		t.Fatal("head too short", first)
	}
	// An unfinished last line counts as a line.
	whole = strings.TrimSuffix(whole, "\n")
	got, _ = run(whole).result(nil, parent, parent, 0, time.Minute)
	shortened(t, got, "exit=0\n", whole, sizes(len(whole), "4210 lines"))
	// One long line is cut at whole characters.
	whole = strings.Repeat("é", limit)
	got, _ = run(whole).result(nil, parent, parent, 0, time.Minute)
	if len(got) > limit || !utf8.ValidString(got) || strings.Contains(got, "?") ||
		!strings.HasPrefix(got, "exit=0\néé") || !strings.Contains(got, "é\n[line 1, ") ||
		!strings.Contains(got, " bytes omitted]\néé") || !strings.HasSuffix(got, "é\n"+sizes(len(whole), "1 line")) {
		t.Fatal(got[:40], got[len(got)-200:])
	}
	// The command's own deadline, while the parent holds, with output
	// within and past the limit.
	deadline, cancel := context.WithTimeout(parent, time.Nanosecond)
	defer cancel()
	<-deadline.Done()
	note := "[Manager stopped this command at its 90-second deadline. Split long work into shorter commands.]"
	if got, ok := run("early").result(&exec.ExitError{}, deadline, parent, -1, 90*time.Second); !ok || got != "exit=stopped\nearly\n"+note {
		t.Fatal(got)
	}
	whole = text.String()
	got, ok = run(whole).result(&exec.ExitError{}, deadline, parent, -1, 90*time.Second)
	if !ok {
		t.Fatal("no answer at the deadline")
	}
	shortened(t, got, "exit=stopped\n", whole, sizes(len(whole), "4210 lines")+"\n"+note)
	// Output past outputCap stops the command there.
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	b = &output{cancel: cancel, keep: true}
	chunk := []byte(strings.Repeat("z", 1<<20-1) + "\n")
	for b.size < outputCap {
		if _, err := b.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := b.Write([]byte("more")); err == nil || n != 0 || ctx.Err() == nil || !b.capped || b.size != outputCap {
		t.Fatal("output cap not enforced", b.size)
	}
	got, ok = b.result(context.Canceled, ctx, parent, -1, time.Minute)
	if !ok || !strings.HasPrefix(got, "exit=stopped\nzzz") || len(got) > limit ||
		!strings.HasSuffix(got, sizes(outputCap, "8 lines")+"\n"+capCut) {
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

// An explicitly selected local Docker engine exercises real filesystem,
// process and network boundaries without requiring a model login.
// Verifies: F1.19, S1.19.1.
func TestLocalContainer(t *testing.T) {
	c := Config{Executable: os.Getenv("MANAGER_TEST_DOCKER"), Socket: os.Getenv("MANAGER_TEST_SOCKET"), Image: os.Getenv("MANAGER_TEST_IMAGE")}
	if c == (Config{}) {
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
