package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"manager/agent"
	"manager/internal/project"
	"manager/internal/testenv"
	"manager/runtime"
)

func snapshot(t *testing.T, h *runtime.Host) runtime.Registry {
	t.Helper()
	r, err := h.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Reject stale and invalid writes before altering registered definitions.
// Omitted records survive an update, including unassigned Roles and Identities.
// Verifies: F1.2.
func TestRegistry(t *testing.T) {
	dir := t.TempDir()
	h, err := runtime.Open(filepath.Join(dir, "state"), filepath.Join(dir, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	c := load(t, "examples/team/compose.yaml")
	for i := 0; i < 2; i++ {
		if rev, err := h.Apply(c, nil); rev != 1 || err != nil {
			t.Fatalf("revision %d: %v", rev, err)
		}
	}
	before := snapshot(t, h)
	old := uint64(0)
	if _, err := h.Apply(c, &old); err == nil {
		t.Fatal("accepted stale revision")
	}
	bad := c.Actors["bob-review"]
	bad.Role = "developer"
	c.Actors["bob-review"] = bad
	if _, err := h.Apply(c, nil); err == nil || !strings.Contains(err.Error(), "not assigned") {
		t.Fatalf("accepted invalid role: %v", err)
	}
	partial := agent.Compose{Version: 1, Team: agent.NewTeam()}
	partial.Identities["alice"] = struct{}{}
	partial.Assignments["alice"] = []string{}
	if _, err := h.Apply(partial, nil); err == nil {
		t.Fatal("orphaned Actor")
	}
	if after := snapshot(t, h); !reflect.DeepEqual(before, after) {
		t.Fatalf("rejected edit changed state: %+v", after)
	}
	partial.Assignments = nil
	partial.Roles["developer"] = agent.Role{Brief: "New brief"}
	if rev, err := h.Apply(partial, &before.Revision); err != nil || rev != 2 {
		t.Fatalf("update %d: %v", rev, err)
	}
	after := snapshot(t, h)
	if len(after.Actors) != 3 || len(after.Identities) != 3 || len(after.Roles) != 3 || after.Roles["developer"].Brief != "New brief" {
		t.Fatal("incorrect merge")
	}
}

// Build the real CLI and issue concurrent, independent invocations. Workers
// must outlive their launcher and keep their original capabilities until stop.
// Verifies: F1.2, F1.3, F1.4, F1.5.
func TestLocalWalkthrough(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "manager")
	if out, err := exec.Command("go", "build", "-o", exe, "../cmd/manager").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	// macOS limits socket paths to 104 bytes. The standard test temp path can
	// already exceed that before the socket filename is appended.
	home, err := os.MkdirTemp(testenv.Temp(), "ar-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	team, err := project.Resolve(home, "../examples/team/compose.yaml", "")
	if err != nil {
		t.Fatal(err)
	}
	h, err := runtime.Open(team.Dir, exe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, a := range []string{"alice-dev", "bob-review", "alice-review"} {
			if err := h.Stop(a); err != nil {
				t.Errorf("cleanup %s: %v", a, err)
			}
		}
	})
	run := func(args ...string) (string, error) {
		cmd := exec.Command(exe, args...)
		cmd.Dir = "../examples/team"
		cmd.Env = append([]string{"MANAGER_HOME=" + home}, testenv.Env()...)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %s (%v)", args, out, err)
		}
		return out
	}
	// The old spelling must reject even a valid team, before registration.
	for _, args := range [][]string{{"compose", "up"}, {"compose", "-f", "compose.yaml", "up", "alice-dev"}} {
		if out, err := run(args...); err == nil || !strings.Contains(out, "manager up") {
			t.Fatalf("expected guidance for %v, got %q (%v)", args, out, err)
		}
	}
	if r := snapshot(t, h); len(r.Actors) != 0 || len(r.Processes) != 0 {
		t.Fatal("rejected command changed the project")
	}
	must("compose", "check")
	must("compose", "apply")
	if r := snapshot(t, h); len(r.Processes) != 0 || len(r.Actors) != 3 {
		t.Fatal("apply must register only")
	}
	var wg sync.WaitGroup
	commands := [][]string{
		{"up"},
		{"up", "-f", "compose.yaml"},
		{"up", "compose.yaml"},
		{"-f", "compose.yaml", "up"},
		{"up", "--if-revision", "1"},
	}
	starts := make([]string, len(commands))
	for i, args := range commands {
		wg.Go(func() {
			out, err := run(args...)
			if err != nil {
				t.Errorf("%v: %s (%v)", args, out, err)
			}
			starts[i] = out
		})
	}
	wg.Wait()
	for _, s := range starts {
		if s != starts[0] {
			t.Fatalf("different starts: %q", starts)
		}
	}
	if out, err := run("up", "--if-revision", "0"); err == nil || !strings.Contains(out, "stale revision") {
		t.Fatalf("expected stale revision, got %s (%v)", out, err)
	}
	r := snapshot(t, h)
	if r.Revision != 1 || len(r.Processes) != 2 || r.Live("alice-review") != nil || r.Live("alice-dev") == nil || r.Live("bob-review") == nil {
		t.Fatalf("bad initial registry: %+v", r)
	}
	first := r.Live("alice-dev").ID
	bob := r.Live("bob-review").ID
	if !strings.Contains(must("inspect", "alice-review"), `"process": null`) {
		t.Fatal("missing dormant Actor")
	}
	if got := must("send", "alice-dev", "hello"); got != "hello" {
		t.Fatal(got)
	}
	if got := must("call", "bob-review", "text.uppercase", "review me"); got != "REVIEW ME" {
		t.Fatal(got)
	}
	if got := must("skill", "bob-review", "review"); !strings.Contains(got, "reproducible") {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"skill", "alice-dev", "review"}, {"call", "alice-dev", "text.uppercase", "test"}, {"call", "bob-review", "text.unknown", "test"}} {
		if out, err := run(args...); err == nil || !strings.Contains(out, "unavailable") {
			t.Fatalf("missing denial for %s: %s", args, out)
		}
	}
	changed := load(t, "examples/team/compose.yaml")
	changed.Roles["reviewer"] = agent.Role{Brief: "Revoke tool access"}
	if _, err := h.Apply(changed, nil); err == nil {
		t.Fatal("live worker lost its grants without a stop")
	}
	changed = load(t, "examples/team/compose.yaml")
	changed.Roles["developer"] = agent.Role{Brief: "New developer brief"}
	if _, err := h.Apply(changed, nil); err != nil {
		t.Fatal(err)
	}
	if snapshot(t, h).Live("alice-dev").Brief == "New developer brief" {
		t.Fatal("mutated running snapshot")
	}
	must("stop", "alice-dev")
	must("start", "alice-dev")
	if err := h.StopProcess("alice-dev", first); err != nil {
		t.Fatal(err)
	}
	r = snapshot(t, h)
	if len(r.Processes) != 3 || r.Live("alice-dev").ID == first || r.Live("bob-review").ID != bob || r.Live("alice-dev").Brief != "New developer brief" {
		t.Fatal("restart did not isolate its change")
	}
	var history []runtime.Process
	if err := json.Unmarshal([]byte(must("history", "alice-dev")), &history); err != nil || len(history) != 2 || history[0].Status != "stopped" || history[1].Status != "running" {
		t.Fatalf("bad history: %v %v", history, err)
	}
	// An unavailable worker executable only fails the new launch.
	broken, err := runtime.Open(team.Dir, filepath.Join(home, "missing"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broken.Up(load(t, "examples/team/review.compose.yaml"), nil); err == nil {
		t.Fatal("expected launch failure")
	}
	r = snapshot(t, h)
	if r.Live("bob-review").ID != bob || r.Processes[len(r.Processes)-1].Status != "failed" {
		t.Fatal("lost worker or failure record")
	}
	must("up", "review.compose.yaml")
	if got := must("ps", "-a"); !strings.Contains(got, "3 registered, 3 running, 0 idle") || !strings.Contains(got, bob) {
		t.Fatalf("bad retry: %s", got)
	}
}
