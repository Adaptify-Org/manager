package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/runtime"
)

// Verifies: F1.17, F1.18, S1.20.1, S2.6.1.
func TestVolume(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	write(t, dir+"/README.md", "secret review")
	login := realDir(t)
	for _, model := range []string{"openai/gpt-5", "anthropic/claude-sonnet-4-5"} {
		t.Run(model, func(t *testing.T) {
			s := newSandbox(t)
			doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, agentfile: Runner, connection: work, networks: [team]}\n", 1)
			write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [read, workspace]}\nvolumes: [/workspace]\n")
			messageSetup(s, doc)
			host := fmt.Sprintf(`version: 2
accounts:
  main:
    driver: docker-agent
    executable: %q
    config_dir: %q
connections:
  work:
    actor: runner
    identity: app
    role: builder
    providers: [{name: default, account: main, model: %s}]
    networks: [team]
    mcp: {manager: [read, workspace]}
    volumes:
      blue: {root: %q, files: [README.md]}
      green: {root: %q, files: [README.md]}
`, exe, login, model, dir, dir)
			path := s.run("connection", "path")
			write(t, path, host)
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			failed := func(args ...string) {
				t.Helper()
				if s.command(ctx, args...).Run() == nil {
					t.Fatal("expected failure", args)
				}
			}
			const spec = "blue:/workspace:ro"
			for _, mount := range []string{"blue:/workspace:rw", "blue:/missing:ro", "other:/workspace:ro", dir + ":/workspace:ro"} {
				failed("mount", "runner", mount, "--save")
			}
			failed("mount", "runner", spec)
			start := func(id, project, prompt string) func(string) {
				t.Helper()
				cmd := s.command(ctx, "run", "runner", "--json")
				cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":%q,"project":%q,"input":{"prompt":"read file %s"}}`, id, project, prompt))
				var out strings.Builder
				cmd.Stdout = &out
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				return func(want string) {
					t.Helper()
					err := cmd.Wait()
					var res runtime.TaskResponse
					if json.Unmarshal([]byte(out.String()), &res) != nil || res.RequestID != id || (want == "" && err == nil) || (want != "" && (err != nil || string(res.Result) != fmt.Sprintf("%q", want))) {
						t.Fatalf("%s: %v %s", id, err, out.String())
					}
				}
			}
			finish := start("live", "", "attach live")
			until := time.Now().Add(5 * time.Second)
			for s.registry().Live("runner") == nil && time.Now().Before(until) {
				time.Sleep(15 * time.Millisecond)
			}
			contains(t, s.run("mount", "runner", spec), "this run", spec)
			q := pending(t, s)
			if q.Tool != "manager.read" || q.Volume != "blue" || q.Target != "/workspace/README.md" {
				t.Fatal(q)
			}
			s.run("unmount", "runner", "/workspace")
			failed("approve", q.ID)
			finish("declined")
			contains(t, s.run("mount", "runner"), "No volumes")
			finish = start("decline-mount", "blue", "")
			q = pending(t, s)
			if q.Tool != "manager.mount" {
				t.Fatal(q)
			}
			s.run("deny", q.ID)
			finish("declined")
			contains(t, s.run("mount", "runner"), "No volumes")
			finish = start("temporary", "blue", "")
			q = pending(t, s)
			s.run("approve", q.ID, "--run")
			contains(t, s.run("mount", "runner"), "this run", spec)
			q = pending(t, s)
			if q.Tool != "manager.read" {
				t.Fatal(q)
			}
			s.run("approve", q.ID)
			finish("received")
			feed := s.run("events", "--request-id", "temporary", "--json")
			contains(t, feed, "permission_pending", "permission_approved", "manager.read", "tool_calls", "succeeded")
			if strings.Contains(feed, "/workspace") || strings.Contains(feed, "blue") || strings.Contains(feed, "secret") {
				t.Fatal("private permission data in application events")
			}
			contains(t, s.run("mount", "runner"), "No volumes")
			finish = start("ask", "blue", "")
			mount := pending(t, s)
			if mount.Tool != "manager.mount" || !strings.Contains(mount.Preview.Content, spec) {
				t.Fatal(mount)
			}
			failed("approve", mount.ID, "--always", "--confirm", "wrong")
			s.run("approve", mount.ID, "--always", "--confirm", mount.Preview.Confirm)
			q = pending(t, s)
			if q.Tool != "manager.read" {
				t.Fatal(q)
			}
			s.run("deny", q.ID)
			finish("declined")
			contains(t, s.run("mount", "runner"), "saved", spec)
			start("wrong-project", "red", "")("")
			const inspect = "inspect workspace"
			finish = start("browse", "blue", inspect)
			q = pending(t, s)
			if q.Tool != "manager.workspace" || q.Target != "/workspace" || q.Volume != "blue" || !strings.Contains(q.Preview.Content, "manager.workspace:blue:/workspace") {
				t.Fatal(q)
			}
			s.run("approve", q.ID, "--always", "--confirm", q.Preview.Confirm)
			finish("received")
			start("inspect-again", "blue", inspect)("received")
			// A runner's ID neither grants another project's volume nor
			// invalidates an existing approval in its authorized project.
			request := fmt.Sprintf(`{"version":1,"request_id":"scoped","project":"blue","workspace_id":%q,"input":{"prompt":"inspect workspace"}}`, strings.Repeat("a", 64))
			s.task("runner", request, true)
			s.task("runner", strings.NewReplacer("scoped", "elsewhere", "blue", "red").Replace(request), false)
			write(t, path, strings.Replace(host, "blue: {root:", "blue: {project: blue, root:", 1))
			start("no-project", "", inspect)("")
			start("unscoped-read", "", "")("")
			finish = start("changed-binding", "blue", inspect)
			q = pending(t, s)
			s.run("deny", q.ID)
			finish("declined")
			write(t, path, host)
			finish = start("one", "blue", "")
			q = pending(t, s)
			if q.Tool != "manager.read" {
				t.Fatal("inspection must not grant file access", q)
			}
			write(t, path, strings.Replace(host, "[README.md]", "[other.md]", 1))
			failed("approve", q.ID)
			write(t, path, host)
			s.run("approve", q.ID)
			finish("received")
			finish = start("remember", "blue", "")
			q = pending(t, s)
			s.run("approve", q.ID, "--always", "--confirm", q.Preview.Confirm)
			finish("received")
			start("replay", "blue", "")("received")
			// A reused alias must not carry a file grant to another profile.
			write(t, path, strings.Replace(host, fmt.Sprintf("config_dir: %q", login), fmt.Sprintf("config_dir: %q", t.TempDir()), 1))
			finish = start("different-profile", "blue", "")
			q = pending(t, s)
			if q.Tool != "manager.read" {
				t.Fatal(q)
			}
			s.run("deny", q.ID)
			finish("declined")
			write(t, path, host)
			finish = start("other-volume", "green", "")
			mount = pending(t, s)
			if mount.Volume != "green" || mount.Tool != "manager.mount" {
				t.Fatal("cross-project mount", mount)
			}
			s.run("approve", mount.ID, "--always", "--confirm", mount.Preview.Confirm)
			q = pending(t, s)
			if q.Tool != "manager.read" || q.Volume != "green" {
				t.Fatal("cross-project read", q)
			}
			s.run("deny", q.ID)
			finish("declined")
			failed("unmount", "runner", "/workspace")
			s.run("unmount", "runner", "green:/workspace:ro")
			start("still-blue", "blue", "")("received")
			s.run("unmount", "runner", "/workspace")
			s.run("mount", "runner", spec, "--save")
			finish = start("after-revoke", "blue", "")
			q = pending(t, s)
			s.run("deny", q.ID)
			finish("declined")
			finish = start("revoked-inspect", "blue", inspect)
			q = pending(t, s)
			s.run("unmount", "runner", "/workspace")
			failed("approve", q.ID)
			finish("declined")
			finish = start("auto-inspect", "blue", inspect)
			q = pending(t, s)
			if q.Tool != "manager.mount" || q.Target != "/workspace" {
				t.Fatal(q)
			}
			s.run("approve", q.ID, "--run")
			q = pending(t, s)
			if q.Tool != "manager.workspace" {
				t.Fatal(q)
			}
			s.run("approve", q.ID)
			finish("received")
			contains(t, s.run("mount", "runner"), "No volumes")
			logs := s.run("logs", "runner", "--json")
			contains(t, logs, "manager.read", "manager.workspace", "manager.mount", "permission_revoked")
			if strings.Contains(logs+s.run("permissions", "--all", "--json"), "secret review") {
				t.Fatal("search query or file contents in history")
			}
			contains(t, s.run("stats", "runner"), "manager.read=")
			write(t, filepath.Join(s.dir, "compose.yaml"), strings.Replace(doc, "agentfile: Runner", "agentfile: Runner, volumes: [blue:/workspace:ro]", 1))
			contains(t, s.run("plan"), "volume:blue:/workspace:ro")
			s.run("compose", "apply")
			contains(t, s.run("mount", "runner"), "compose", spec)
			finish = start("declared", "blue", "")
			q = pending(t, s)
			if q.Tool != "manager.read" {
				t.Fatal(q)
			}
			s.run("approve", q.ID, "--run")
			finish("received")
			if strings.Contains(s.run("permissions", "--all", "--json"), dir) {
				t.Fatal("host directory disclosed")
			}
			if info, err := os.Stat(filepath.Join(filepath.Dir(path), "mount-runner.compose.yaml")); err != nil || info.Mode().Perm() != 0600 {
				t.Fatal(err)
			}
			s.checkPrivate()
		})
	}
}
