package tests

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Drop a live observer, then stop one task while a sibling and later a
// replacement hold slots on the same Actor. Both IDs are checked by the
// runtime before a stop can be sent.
// Verifies: S1.3.1, S2.6.1, F1.14.
func TestStopProcessID(t *testing.T) {
	s := newSandbox(t)
	controlHost(t, s)
	write(t, filepath.Join(s.dir, "duration.yaml"), "version: 1\nlimits: {duration: unlimited}\n")
	s.run("compose", "apply", "duration.yaml")
	contains(t, s.run("inspect", "chat"), "unlimited")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	start := func(key string) (string, func()) {
		t.Helper()
		cmd := s.command(ctx, "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":"hold-secret"}}`, key))
		var out strings.Builder
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line, disconnect := s.watch("events", "--json", "--request-id", key)
		first := line()
		disconnect()
		p := s.registry().Live("chat")
		if p == nil || p.RequestID != key {
			t.Fatal("observer changed task", key)
		}
		contains(t, first, p.ID, `"event":"start"`, key)
		return p.ID, func() {
			t.Helper()
			if cmd.Wait() == nil {
				t.Fatal("stopped task reported success")
			}
			contains(t, out.String(), p.ID, `"status":"stopped"`, "interrupted")
		}
	}
	first, waitFirst := start("first")
	second, waitSecond := start("second")
	refuse := func(args ...string) {
		t.Helper()
		if s.command(ctx, args...).Run() == nil {
			t.Fatal("accepted", args)
		}
	}
	refuse("stop", "chat")
	refuse("stop", first, "--request-id", "second")
	refuse("-p", "different", "stop", first)
	contains(t, s.run("stop", first, "--request-id", "first", "--json"), first, "first", "stopped")
	waitFirst()
	if got := s.run("ps", "-q"); got != second {
		t.Fatal(got)
	}
	third, waitThird := start("third")
	refuse("stop", first)
	contains(t, s.run("ps", "-q"), second, third)
	s.run("stop", second)
	waitSecond()
	s.run("stop", third)
	waitThird()
	out, err := s.command(ctx, "events", "--process", first, "--json").Output()
	if err != nil || strings.Count(string(out), "\n") != 2 || strings.Contains(string(out), second) {
		t.Fatal(err, string(out))
	}
	contains(t, string(out), first, "stopped", "interrupted")
	contains(t, s.run("events", "--process", first), "request=first", "error=interrupted")
	s.checkPrivate()
}

// Follow commits rather than just the set of currently active workers.
// A short task must appear even if both transitions fall between samples.
// Verifies: S2.6.1, S1.3.1.
func TestProcessEvents(t *testing.T) {
	s := newSandbox(t)
	id := strings.Fields(s.run("up", "bob-review"))[1]
	run := func(key string) string {
		body := fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"text":"secret"}}`, key)
		return s.task("alice-dev", body, true).ProcessID
	}
	run("historical")
	line, disconnect := s.watch("events", "--json")
	contains(t, line(), id, "start")
	short := run("quick")
	contains(t, line(), short, "start", "quick")
	contains(t, line(), short, "succeeded", "quick")
	s.run("stop", id)
	contains(t, line(), id, "stopped")
	disconnect()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	out, err := s.command(ctx, "events", "--request-id", "quick", "--json").Output()
	if err != nil || strings.Count(string(out), "\n") != 2 || strings.Contains(string(out), "secret") {
		t.Fatal(err, string(out))
	}
	for _, args := range [][]string{{"--process", "unknown"}, {"--process", id, "--request-id", "quick"}, {"--request-id", "bad id"}} {
		if s.command(ctx, append([]string{"events"}, args...)...).Run() == nil || ctx.Err() != nil {
			t.Fatal("accepted", args)
		}
	}
	s.checkPrivate()
}

// Use IDs from the home-wide ps even outside the worker's project.
// Identical application request IDs in two teams require an explicit scope.
// Verifies: S2.6.1, S1.3.1.
func TestProcessAcrossProjects(t *testing.T) {
	s := newSandbox(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, name := range []string{"red", "blue"} {
		s.run("-p", name, "compose", "apply")
		s.input(`{"version":1,"request_id":"r1","input":{"text":"hello"}}`, "-p", name, "run", "alice-dev", "--json")
	}
	if out, err := s.command(ctx, "events", "--request-id", "r1", "--json").CombinedOutput(); err == nil || !strings.Contains(string(out), "ambiguous") {
		t.Fatal("expected ambiguous request", err, string(out))
	}
	contains(t, s.run("-p", "red", "events", "--request-id", "r1", "--json"), `"project":"red"`, "succeeded")
	s.run("-p", "red", "up", "bob-review")
	t.Cleanup(func() { s.command(context.Background(), "-p", "red", "down").Run() })
	id := s.run("ps", "-q")
	line, closeFeed := s.watch("events", "--json")
	contains(t, line(), id, `"project":"red"`, "start")
	if s.command(ctx, "-p", "blue", "stop", id).Run() == nil {
		t.Fatal("stopped the wrong project")
	}
	contains(t, s.run("stop", id, "--json"), id, "stopped")
	contains(t, line(), id, "stopped")
	closeFeed()
	contains(t, s.run("events", "--process", id, "--json"), "stopped", `"project":"red"`)
}
