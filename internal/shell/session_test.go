package shell

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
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
