package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"manager/agent"
)

func load(t *testing.T, name string) agent.Compose {
	t.Helper()
	c, err := agent.Load(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// The sample team and its review entry point work outside the repository.
// Verifies: F1.1.
func TestComposition(t *testing.T) {
	copyDir := t.TempDir()
	if err := os.CopyFS(copyDir, os.DirFS("../examples/team")); err != nil {
		t.Fatal(err)
	}
	c, err := agent.Load(filepath.Join(copyDir, "review.compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Actors) != 3 || len(c.Identities) != 3 || len(c.Roles) != 3 || !slices.Equal(c.Start, []string{"alice-dev", "bob-review", "alice-review"}) {
		t.Fatalf("incorrect team: %+v", c)
	}
	if len(c.Assignments["charlie"]) != 0 || !slices.Equal(c.Assignments["alice"], []string{"developer", "reviewer"}) {
		t.Fatal("incorrect assignments")
	}
	if c.Actors["bob-review"].Agentfile != "Agentfile" || c.AccessFor("bob-review").Skills["review"] == "" {
		t.Fatal("the copied team lost its local Agentfile or review skill")
	}
}

// Resolve nested includes relative to the declaring file exactly once.
// Verifies: F1.1.
func TestRelativeIncludes(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bundled"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "bundled", "Agentfile"), "version: 1\ndriver: echo\n")
	write(t, filepath.Join(dir, "bundled", "base.yaml"), `version: 1
identities: {alice: {}}
roles: {reader: {brief: Read}}
assignments: {alice: [reader]}
actors: {one: {identity: alice, role: reader, agentfile: Agentfile}}
start: [one]
`)
	path := filepath.Join(dir, "run.yaml")
	write(t, path, "version: 1\ninclude: [bundled/base.yaml, bundled/base.yaml]\nstart: [one]\n")
	result, err := agent.Load(path)
	if err != nil || len(result.Start) != 1 || result.Actors["one"].Agentfile != "bundled/Agentfile" {
		t.Fatalf("relative definition: %+v %v", result, err)
	}
}

// Reject ambiguous input, malformed definitions and out-of-tree includes.
// Verifies: F1.1.
func TestBadInput(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "composition")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "outside"), "version: 1\n")
	if err := os.Symlink("../outside", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "base"), "version: 1\nroles: {r: {brief: One}}\n")
	write(t, filepath.Join(root, "Agentfile"), "version: 1\ndriver: echo\ncommand: arbitrary\n")
	for _, tc := range []struct{ name, body, fragment string }{
		{"cycle", "include: [file]", "cycle"},
		{"conflict", "include: [base]\nroles: {r: {brief: Two}}", "conflicting role"},
		{"duplicate", "roles: {}\nroles: {}", "already defined"},
		{"escape", "include: [../outside]", ""},
		{"symlink", "include: [link]", ""},
		{"schema", "roless: {}", "roless"},
		{"renamed", "actors: {dev: {agentfile: Agentfile, runner_instances: true}}", "runner_instances is now instances"},
		{"multidoc", "---\nversion: 1", "one YAML"},
		{"assignment", "assignments: {bob: [reader]}", "unknown identity"},
		{"start", "start: [missing]", "unknown actor"},
		{"permissions", "roles: {r: {brief: Work, permissions: [shell]}}", "unsupported permission"},
		{"driver", "actors: {dev: {driver: echo, agentfile: Agentfile}}", "exactly one"},
		{"untrusted", "actors: {dev: {agentfile: Agentfile}}", "command"},
		{"provider", "networks: {tools: {services: [remote]}}", "unknown host service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(root, "file")
			write(t, path, "version: 1\n"+tc.body+"\n")
			if _, err := agent.Load(path); err == nil || !strings.Contains(err.Error(), tc.fragment) {
				t.Fatalf("expected rejection containing %q, got %v", tc.fragment, err)
			}
		})
	}
}

// A missing Role grant, agent request, network connection or tool name
// must independently remove MCP access.
// Verifies: F1.4.
func TestPermissions(t *testing.T) {
	const name = "bob-review"
	for _, remove := range []string{"role", "request", "network", "service", "tool"} {
		t.Run(remove, func(t *testing.T) {
			c := load(t, "examples/team/compose.yaml")
			a := c.Actors[name]
			switch remove {
			case "role":
				c.Roles[a.Role] = agent.Role{Brief: "read"}
			case "request":
				a.Agent.Permissions = nil
			case "network":
				a.Networks = nil
			case "service":
				c.Networks["workbench"] = agent.Network{}
			case "tool":
				a.Agent.MCP = nil
			}
			c.Actors[name] = a
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
			if _, err := c.AccessFor(name).CallTool("text.uppercase", "hello"); err == nil {
				t.Fatal("unexpected access")
			}
		})
	}
}
