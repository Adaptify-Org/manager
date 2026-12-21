package tests

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/project"
	"manager/internal/testenv"
	"manager/runtime"
)

// Every invocation uses a separate CLI process, just as a shell would.
// A named project is passed to every command, as an application does.
type sandbox struct {
	t                       *testing.T
	exe, home, dir, project string
}

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	root, err := os.MkdirTemp(testenv.Temp(), "mgr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Each development copy keeps its short temp link in /private/tmp.
		real, err := filepath.EvalSymlinks(root)
		links, _ := filepath.Glob("/private/tmp/m-*")
		for _, link := range links {
			if dest, problem := os.Readlink(link); err == nil && problem == nil && strings.HasPrefix(dest, real+"/") {
				os.Remove(link)
			}
		}
		os.RemoveAll(root)
	})
	s := sandbox{t, filepath.Join(root, "manager"), filepath.Join(root, "state"), filepath.Join(root, "one", "team"), ""}
	if out, err := exec.Command("go", "build", "-o", s.exe, "../cmd/manager").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	s.copyTeam()
	return s
}

func (s sandbox) copyTeam() {
	s.t.Helper()
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.CopyFS(s.dir, os.DirFS("../examples/team")); err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() {
		if out, err := s.command(context.Background(), "down").CombinedOutput(); err != nil {
			s.t.Errorf("cleanup: %s %v", out, err)
		}
	})
}

func (s sandbox) command(ctx context.Context, args ...string) *exec.Cmd {
	if s.project != "" {
		args = append([]string{"-p", s.project}, args...)
	}
	cmd := exec.CommandContext(ctx, s.exe, args...)
	cmd.Dir = s.dir
	cmd.Env = append([]string{"MANAGER_HOME=" + s.home}, testenv.Env()...)
	return cmd
}

func (s sandbox) run(args ...string) string {
	s.t.Helper()
	out, err := s.command(s.t.Context(), args...).CombinedOutput()
	if err != nil {
		s.t.Fatalf("%v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func (s sandbox) registry() runtime.Registry {
	s.t.Helper()
	var r runtime.Registry
	if err := json.Unmarshal([]byte(s.run("list")), &r); err != nil {
		s.t.Fatal(err)
	}
	return r
}

func contains(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Fatalf("missing %q in %s", w, text)
		}
	}
}

// A preview on an empty home is pure. An invalid target cannot register
// anything, even when a valid target came first.
// Verifies: F2.1, F2.3.
func TestPreviewSelection(t *testing.T) {
	s := newSandbox(t)
	var p runtime.Preview
	if err := json.Unmarshal([]byte(s.run("plan", "--json", "alice-review", "alice-review")), &p); err != nil {
		t.Fatal(err)
	}
	starts := 0
	for _, change := range p.Changes {
		if change.Action == "start" {
			starts++
			if change.Name != "alice-review" {
				t.Fatal(change)
			}
		}
	}
	if p.Revision != 0 || p.Proposed != 1 || starts != 1 {
		t.Fatal(p)
	}
	contains(t, s.run("plan"), "mcp:text.uppercase", "skill:review", "skills.read", "mcp.call")
	if out, err := s.command(t.Context(), "up", "alice-dev", "missing").CombinedOutput(); err == nil || !strings.Contains(string(out), "missing") {
		t.Fatalf("unknown target: %s %v", out, err)
	}
	if _, err := os.Stat(s.home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview or rejected up touched registry: %v", err)
	}
	contains(t, s.run("compose", "-f", "review.compose.yaml", "config"), "alice-review")
	contains(t, s.run("up", "-f", "review.compose.yaml"), "alice-dev", "alice-review", "bob-review")
}

// Two directories may share a basename. Named projects are an explicit
// opt-in to sharing, and an old unscoped registry remains accessible.
// AC-0006 compares host-wide and scoped reports from unrelated directories.
// Verifies: F2.2, F2.4, F2.7.
func TestProjectScope(t *testing.T) {
	a := newSandbox(t)
	observer := a
	observer.dir = filepath.Dir(a.home) // no compose file here
	contains(t, observer.run("ps"), "0 running")
	if got := observer.run("ps", "--json"); !strings.Contains(got, `"actors": []`) {
		t.Fatal(got)
	}
	if _, err := os.Stat(a.home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ps touched a missing home: %v", err)
	}
	b := a
	b.dir = filepath.Join(filepath.Dir(a.home), "two", "team")
	b.copyTeam()
	first := a.run("up", "alice-review")
	second := b.run("up", "alice-review")
	if first == second {
		t.Fatal("sibling teams shared a worker")
	}
	contains(t, b.run("-f", filepath.Join(a.dir, "compose.yaml"), "ps"), strings.Fields(first)[1])
	t.Cleanup(func() {
		for _, args := range [][]string{{"-p", "shared", "down"}, {"--legacy", "down"}} {
			if out, err := a.command(context.Background(), args...).CombinedOutput(); err != nil {
				t.Errorf("%v: %s %v", args, out, err)
			}
		}
	})
	named := a.run("up", "-p", "shared", "alice-dev")
	contains(t, b.run("--project", "shared", "ps"), strings.Fields(named)[1])
	old := a.run("--legacy", "up", "bob-review")
	contains(t, b.run("--legacy", "ps"), strings.Fields(old)[1])
	ids := []string{strings.Fields(first)[1], strings.Fields(second)[1], strings.Fields(named)[1], strings.Fields(old)[1]}
	all := observer.run("ps")
	contains(t, all, "12 registered, 4 running, 8 idle", "DRIVER", "echo", "alice-review", "alice-dev", "bob-review")
	if all != observer.run("ps", "-a") || all != a.run("ps") {
		t.Fatal("agent list depends on directory or -a")
	}
	table := observer.run("ps", "--filter", "status=running")
	contains(t, table, "PROJECT", "shared", "legacy", "4 running")
	if strings.Count(table, "team@p-") != 2 || strings.Contains(table, " idle ") {
		t.Fatal(table)
	}
	contains(t, table, ids...)
	if got := observer.run("ps", "--json"); got != a.run("ps", "--json") {
		t.Fatalf("status depends on directory: %s", got)
	}
	var result struct {
		Actors []struct {
			Project   string
			ProjectID string `json:"project_id"`
			Actor     string
			Status    string
			Process   string
		}
	}
	if err := json.Unmarshal([]byte(observer.run("ps", "--json")), &result); err != nil || len(result.Actors) != 12 {
		t.Fatal(result, err)
	}
	if err := json.Unmarshal([]byte(observer.run("ps", "--filter", "status=running", "--json")), &result); err != nil {
		t.Fatal(err)
	}
	projects := map[string]bool{}
	for _, row := range result.Actors {
		if row.Project == "" || row.ProjectID == "" || row.Status != "running" || row.Process == "" || projects[row.ProjectID] {
			t.Fatal(row)
		}
		projects[row.ProjectID] = true
	}
	if len(projects) != 4 {
		t.Fatal(result)
	}
	contains(t, observer.run("ps", "--all"), "12 registered, 4 running, 8 idle")
	contains(t, observer.run("ps", "--filter", "status=idle"), "8 registered, 0 running, 8 idle")
	if got := observer.run("ps", "-q", "--filter", "project=shared"); got != ids[2] {
		t.Fatal(got)
	}
	filtered := observer.run("ps", "--quiet", "--filter", "identity=alice", "--filter", "role=reviewer", "--filter", "actor=alice-review", "--filter", "actor=bob-review")
	contains(t, filtered, ids[0], ids[1])
	if len(strings.Fields(filtered)) != 2 {
		t.Fatal(filtered)
	}
	if got := a.run("compose", "ps", "-q"); got != ids[0] {
		t.Fatal(got)
	}
	contains(t, a.run("down"), "1 stopped")
	contains(t, a.run("down"), "0 stopped")
	r := a.registry()
	if len(r.Actors) != 3 || len(r.Processes) != 1 || r.Processes[0].Status != "stopped" {
		t.Fatal("lost history or registrations")
	}
	if got := observer.run("ps", "-a"); strings.Contains(got, ids[0]) || !strings.Contains(got, "3 running, 9 idle") {
		t.Fatal(got)
	}
	contains(t, b.run("ps"), ids[1])
	contains(t, a.run("-p", "shared", "ps"), strings.Fields(named)[1])
	contains(t, a.run("--legacy", "ps"), strings.Fields(old)[1])
}

// Status and resource inspection agree on both idle and live Actors.
// Verifies: F2.1, F2.5.
func TestProjectViews(t *testing.T) {
	s := newSandbox(t)
	out := s.run("up", "alice-review", "alice-review")
	if strings.Count(out, "running") != 1 {
		t.Fatal(out)
	}
	id := strings.Fields(out)[1]
	contains(t, s.run("compose", "ps"), "PROJECT", "team", "alice-review", "bob-review", "alice-dev", id, "3 registered, 1 running, 2 idle")
	var status struct {
		Project string
		Actors  []struct{ Actor, Identity, Role, Status, Process string }
	}
	if err := json.Unmarshal([]byte(s.run("-f", "compose.yaml", "ps", "--json")), &status); err != nil {
		t.Fatal(err)
	}
	if status.Project != "team" || len(status.Actors) != 3 {
		t.Fatal(status)
	}
	a := status.Actors[1]
	if a.Actor != "alice-review" || a.Identity != "alice" || a.Role != "reviewer" || a.Process != id || a.Status != "running" || status.Actors[0].Status != "idle" || status.Actors[2].Process != "" {
		t.Fatal(status)
	}
	for resource, key := range map[string]string{"actor": "alice-review", "role": "reviewer", "identity": "alice", "network": "workbench", "process": id} {
		var records map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s.run(resource, "list")), &records); err != nil {
			t.Fatal(err)
		}
		if _, ok := records[key]; !ok || !json.Valid([]byte(s.run(resource, "inspect", key))) {
			t.Fatalf("%s missing %s", resource, key)
		}
	}
	contains(t, s.run("inspect", "alice-review"), id, "uppercase", "reviewer")
}

// Brief edits affect the next run. Changes to live access must be
// visible as conflicts and leave the registry byte-for-byte unchanged.
// Verifies: F2.3, F2.4.
func TestPreviewAndRestart(t *testing.T) {
	s := newSandbox(t)
	s.run("up")
	original := s.registry()
	bob := original.Live("bob-review").ID
	alice := original.Live("alice-dev").ID
	catalog := filepath.Join(s.dir, "catalog.compose.yaml")
	data, err := os.ReadFile(catalog)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "Check a change and report findings.", "New review brief.", 1)
	if err := os.WriteFile(catalog, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	contains(t, s.run("plan"), "restart needed", "bob-review", "revision 1 -> 2")
	if s.registry().Revision != 1 {
		t.Fatal("plan committed a revision")
	}
	s.run("up")
	r := s.registry()
	if r.Live("bob-review").ID != bob || r.Live("bob-review").Brief == "New review brief." {
		t.Fatal("implicit restart")
	}
	s.run("restart", "bob-review")
	r = s.registry()
	if r.Live("alice-dev").ID != alice || r.Live("bob-review").ID == bob || r.Live("bob-review").Brief != "New review brief." || len(r.Processes) != 3 {
		t.Fatal("wrong process restarted")
	}
	contains(t, s.run("history", "bob-review"), bob, "stopped", r.Live("bob-review").ID)
	blocked := strings.Replace(edited, "skills.read, mcp.call", "skills.read", 1)
	if err := os.WriteFile(catalog, []byte(blocked), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := project.Resolve(s.home, filepath.Join(s.dir, "compose.yaml"), "")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		data, err := os.ReadFile(filepath.Join(p.Dir, "registry.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := snapshot()
	cmd := s.command(t.Context(), "plan", "--json")
	out, err := cmd.Output()
	if err == nil || !json.Valid(out) {
		t.Fatalf("expected blocked JSON: %s %v", out, err)
	}
	contains(t, string(out), "blocked", "stop bob-review", "revoke", "mcp:text.uppercase")
	if err := s.command(t.Context(), "up").Run(); err == nil {
		t.Fatal("blocked up succeeded")
	}
	if snapshot() != before {
		t.Fatal("blocked change modified registry")
	}
}

// Begin a long-running CLI command with a bounded lifetime. Read its output
// as the readiness signal so tests have no guessed startup delays.
func (s sandbox) watch(args ...string) (func() string, func()) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 15*time.Second)
	s.t.Cleanup(cancel)
	cmd := s.command(ctx, args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	lines := bufio.NewScanner(pipe)
	return func() string {
			s.t.Helper()
			if !lines.Scan() {
				s.t.Fatalf("unexpected end of %v: %v", args, lines.Err())
			}
			return lines.Text()
		},
		func() {
			s.t.Helper()
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				s.t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				s.t.Fatal(err)
			}
		}
}

// A follow session reports each transition once, without private payloads.
// Interrupting foreground up releases only workers owned by this invocation.
// Verifies: F2.4, F2.6.
func TestLifecycleStreams(t *testing.T) {
	s := newSandbox(t)
	id := strings.Fields(s.run("up", "bob-review"))[1]
	line, stop := s.watch("up", "--foreground", "bob-review", "alice-dev")
	contains(t, line(), id)
	contains(t, line(), "alice-dev")
	stop()
	r := s.registry()
	if r.Live("alice-dev") != nil || r.Live("bob-review").ID != id {
		t.Fatal("foreground ownership violated")
	}
	s.run("send", "bob-review", "private-message")
	s.run("call", "bob-review", "text.uppercase", "private-tool")
	line, stop = s.watch("logs", "-f", "bob-review")
	contains(t, line(), id, "start")
	next := strings.Fields(s.run("restart", "bob-review"))[1]
	contains(t, line(), id, "stopped")
	contains(t, line(), next, "start")
	stop()
	log := s.run("logs", "--json", "bob-review")
	events := strings.Split(log, "\n")
	if len(events) != 3 || strings.Contains(log, "private-") || strings.Contains(log, "alice-dev") {
		t.Fatal(log)
	}
	for _, event := range events {
		if !json.Valid([]byte(event)) {
			t.Fatal(event)
		}
	}
}
