package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"manager/agent"
)

// Verify both provider adapters, the actual MCP transport, and per-Process
// disposal with a real local image. No external provider login is needed.
// Verifies: F1.19, F1.20, S1.20.1, S2.6.1.
func TestShellProvider(t *testing.T) {
	docker, socket, image := os.Getenv("MANAGER_TEST_DOCKER"), os.Getenv("MANAGER_TEST_SOCKET"), os.Getenv("MANAGER_TEST_IMAGE")
	if docker == "" && socket == "" && image == "" {
		t.Skip("set MANAGER_TEST_DOCKER, MANAGER_TEST_SOCKET and MANAGER_TEST_IMAGE")
	}
	dir := t.TempDir()
	provider := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, model := range []string{"openai/gpt-5", "anthropic/claude-sonnet-4-5"} {
		t.Run(model, func(t *testing.T) {
			s := newSandbox(t)
			s.dir = filepath.Join(dir, driver)
			if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(s.dir, "Agentfile")
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			write(t, file, strings.Replace(string(data), "driver: docker-agent", "driver: "+driver, 1))
			s.run("compose", "apply")
			binding := fmt.Sprintf(`version: 1
connections:
  builder:
    actor: builder
    identity: team
    role: builder
    driver: docker-agent
    model: %s
    executable: %q
    config_dir: %q
    networks: [local]
    mcp: {manager: [shell]}
    shell: {executable: %q, socket: %q, image: %q}
`, model, provider, dir, docker, socket, image)
			path := s.run("connection", "path")
			for _, bad := range []string{
				strings.Replace(binding, "[shell]", "[]", 1),
				strings.Split(binding, "    shell:")[0],
				strings.Replace(binding, image, "untrusted:latest", 1),
			} {
				write(t, path, bad)
				if s.command(t.Context(), "connection", "check", "builder").Run() == nil {
					t.Fatal("accepted incomplete shell grant")
				}
			}
			write(t, path, binding)
			// A fallback cannot silently switch the Actor to another image.
			compose := filepath.Join(s.dir, "compose.yaml")
			definition, err := os.ReadFile(compose)
			if err != nil {
				t.Fatal(err)
			}
			write(t, compose, strings.Replace(string(definition), "connection: builder", "connection: [builder, backup]", 1))
			s.run("compose", "apply")
			alternate := "sha256:" + strings.Repeat("0", 64)
			backup := strings.Replace(strings.SplitN(binding, "connections:\n", 2)[1], "  builder:", "  backup:", 1)
			write(t, path, binding+strings.Replace(backup, image, alternate, 1))
			if s.command(t.Context(), "connection", "check", "builder").Run() == nil {
				t.Fatal("accepted conflicting fallback images")
			}
			write(t, path, binding+strings.Replace(backup, "shell: {", "shell: {persist: true, ", 1))
			if s.command(t.Context(), "connection", "check", "builder").Run() == nil {
				t.Fatal("accepted conflicting fallback persistence")
			}
			write(t, path, binding+backup)
			contains(t, s.run("inspect", "builder", "--json=false"), "Shell workspace", "temporary")
			for _, id := range []string{"one", "two"} {
				out := s.task("builder", fmt.Sprintf(`{"version":1,"request_id":"%s","input":{"prompt":"run scratch check"}}`, id), true)
				if string(out.Result) != `"isolated"` {
					t.Fatal(out)
				}
			}
			trace := s.run("trace", "two", "--json")
			contains(t, trace, `"manager.shell": 2`, `"results": 2`)
			for _, private := range []string{"private-shell-result", "cat note", socket, image} {
				if strings.Contains(trace+s.run("list"), private) {
					t.Fatal("private shell data leaked into history")
				}
			}
			persistent := strings.ReplaceAll(binding+backup, "shell: {", "shell: {persist: true, ")
			write(t, path, persistent)
			contains(t, s.run("inspect", "builder", "--json"), `"shell_workspace": "persistent"`, `"supports_workspace_id": true`)
			for i, tc := range []struct{ project, action string }{
				{"alpha", "new saved workspace"},
				{"beta", "new saved workspace"},
				{"", "new saved workspace"},
				{"alpha", "resume saved workspace"},
				{"beta", "resume saved workspace"},
			} {
				body := fmt.Sprintf(`{"version":1,"request_id":"saved-%d","project":%q,"input":{"prompt":"run scratch check %s"}}`, i, tc.project, tc.action)
				if got := s.task("builder", body, true); string(got.Result) != `"isolated"` {
					t.Fatal(got)
				}
			}
			// Two runners and the unscoped caller share one Actor and project.
			// Save via run, then resume each from a new interactive session.
			red, blue := strings.Repeat("a", 64), strings.Repeat("b", 64)
			for i, tc := range []struct{ id, runner, action string }{
				{red, "red", "new"}, {blue, "blue", "new"},
				{red, "red", "resume"}, {blue, "blue", "resume"},
			} {
				body := fmt.Sprintf(`{"version":1,"request_id":"runner-%d","project":"alpha","workspace_id":%q,"input":{"prompt":"run scratch check %s saved workspace runner %s"}}`, i, tc.id, tc.action, tc.runner)
				if tc.action == "new" {
					s.task("builder", body, true)
				} else {
					contains(t, s.input(body, "session", "builder", "--json"), `"result":"isolated"`)
				}
			}
			report := s.run("list") + s.run("trace", "runner-2", "--json") + s.run("logs", "builder", "--json") + s.run("inspect", "builder", "--json")
			feed := s.run("events", "--request-id", "runner-2", "--json")
			contains(t, feed, `"event":"tool_calls"`, `"tool":"manager.shell"`, `"count":2`)
			report += feed
			for _, private := range []string{"private-shell-result", "private-handoff", "cat MEMORY.md", socket, image, red, blue, "workspace_scope"} {
				if strings.Contains(report, private) {
					t.Fatal("private workspace data leaked into metadata")
				}
			}
			write(t, path, binding+backup)
			s.task("builder", `{"version":1,"request_id":"temporary","project":"alpha","input":{"prompt":"run scratch check"}}`, true)
			write(t, path, persistent)
			s.task("builder", `{"version":1,"request_id":"restored","project":"alpha","input":{"prompt":"run scratch check resume saved workspace"}}`, true)
		})
	}
}

// An external MCP client or an echo worker has no shell. A missing
// mcp.call grant on the Role removes the tool from effective access.
// Verifies: F1.19.
func TestShellAccess(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "compose.yaml")
	team, err := agent.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(team.AccessFor("builder").MCP["manager"]) != 1 {
		t.Fatal("missing tool")
	}
	team.Roles["builder"] = agent.Role{Brief: "No access"}
	if len(team.AccessFor("builder").MCP) != 0 {
		t.Fatal("Role did not restrict tools")
	}
	for _, driver := range []string{"mcp", "echo"} {
		write(t, filepath.Join(dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		if _, err := agent.Load(file); err == nil || !strings.Contains(err.Error(), "manager.shell") {
			t.Fatal("wrong rejection", err)
		}
	}
}
