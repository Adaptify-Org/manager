package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/internal/driver"
)

const messageTeam = `version: 1
identities: {app: {}}
roles:
  builder: {brief: Ask the reviewer., permissions: [mcp.call]}
  review: {brief: Check the result., permissions: [mcp.call]}
  denied: {brief: Not visible.}
assignments: {app: [builder, review, denied]}
networks:
  team: {services: [manager]}
  other: {services: [manager]}
  public: {services: [text]}
actors:
  builder: {identity: app, role: builder, agentfile: Agentfile, networks: [team, public]}
  reviewer: {identity: app, role: review, agentfile: Agentfile, networks: [team]}
  hidden: {identity: app, role: review, agentfile: Agentfile, networks: [other, public]}
  dormant: {identity: app, role: review, agentfile: Agentfile, networks: [team]}
  blocked: {identity: app, role: denied, agentfile: Agentfile, networks: [team]}
  observer: {identity: app, role: review, agentfile: ReadOnly, networks: [team]}
start: [builder, reviewer, hidden, blocked, observer]
`

const messageAgent = "version: 1\ndriver: echo\npermissions: [mcp.call]\nmcp: {manager: [list, send]}\n"

func messageSetup(s sandbox, compose string) {
	write(s.t, filepath.Join(s.dir, "compose.yaml"), compose)
	write(s.t, filepath.Join(s.dir, "Agentfile"), messageAgent)
	write(s.t, filepath.Join(s.dir, "ReadOnly"), strings.Replace(messageAgent, "list, send", "list", 1))
	s.run("up")
}

// A real stdio client sees the same grants as the CLI. Sharing a network
// without the Manager service cannot bridge two unrelated teams. Neither
// an attached client nor manager call gets a meter line.
// Verifies: F1.11, F1.4, F1.22.
func TestActorMessaging(t *testing.T) {
	s := newSandbox(t)
	messageSetup(s, messageTeam)
	const directory = `[{"actor":"reviewer","role":"review","brief":"Check the result."}]`
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, "mcp", "builder"), TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	contains(t, session.InitializeResult().Instructions, directory)
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 || tools.Tools[0].Description == "" || tools.Tools[1].Description == "" {
		t.Fatal(tools, err)
	}
	call := func(tool string, args map[string]string, want string) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if !result.IsError {
				t.Fatal("expected tool denial", result)
			}
			return
		}
		if result.IsError || len(result.Content) != 1 || result.Content[0].(*mcp.TextContent).Text != want {
			t.Fatal(tool, result)
		}
	}
	call("list", map[string]string{}, directory)
	call("list", map[string]string{"role": "builder"}, "[]")
	call("list", map[string]string{"role": "review"}, directory)
	call("send", map[string]string{"actor": "reviewer", "message": "secret text"}, "secret text")
	for _, name := range []string{"builder", "hidden", "blocked", "observer", "dormant", "unknown"} {
		call("send", map[string]string{"actor": name, "message": "secret"}, "")
	}
	// A message has the bound of any request, 1 MiB.
	call("send", map[string]string{"actor": "reviewer", "message": strings.Repeat("x", 65537)}, strings.Repeat("x", 65537))
	call("send", map[string]string{"actor": "reviewer", "message": strings.Repeat("x", 1<<20+1)}, "")
	if got := s.run("call", "builder", "manager.list", "{}"); got != directory {
		t.Fatal(got)
	}
	for _, src := range []string{"observer", "blocked"} {
		if s.command(ctx, "call", src, "manager.send", `{"actor":"reviewer","message":"secret"}`).Run() == nil {
			t.Fatal("missing permission", src)
		}
	}
	s.run("stop", "reviewer")
	call("list", map[string]string{}, "[]")
	call("send", map[string]string{"actor": "reviewer", "message": "secret"}, "")
	s.run("start", "reviewer")
	call("list", map[string]string{}, directory)
	s.run("restart", "builder")
	call("list", map[string]string{}, "")
	call("send", map[string]string{"actor": "reviewer", "message": "secret"}, "")
	s.checkPrivate()
}

// Verifies: F1.11.
func TestRecipientOnly(t *testing.T) {
	s := newSandbox(t)
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {review: {brief: Review., permissions: [mcp.call]}}
assignments: {app: [review]}
networks: {team: {services: [manager]}}
actors:
  reviewer: {identity: app, role: review, agentfile: Reviewer, connection: approved, networks: [team]}
`)
	write(t, filepath.Join(s.dir, "Reviewer"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [send]}\n")
	s.run("compose", "apply")
	dir := t.TempDir()
	exe := script(t, dir, "docker-agent", engineStart+`
case "$config" in *toolsets*) exit 7;; esac
echo '{"type":"agent_choice","content":"reviewed"}'
`+engineStop)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: reviewer, identity: app, role: review, providers: [{name: codex, account: main, model: openai/gpt-5}], networks: [team], mcp: {manager: [send]}}
`, exe, dir))
	r := s.task("reviewer", `{"version":1,"request_id":"solo","input":{"prompt":"check draft"}}`, true)
	if string(r.Result) != `"reviewed"` {
		t.Fatal(r)
	}
}

// A delegated task has no messaging tools. Host approval is checked
// again for every call. Ordinary model tasks cannot add their own tools.
// Verifies: F1.11, F1.9, F2.8.
func TestModelMessages(t *testing.T) {
	s := newSandbox(t)
	doc := strings.Replace(messageTeam, "agentfile: Agentfile, networks: [team]}", "agentfile: Reviewer, connection: approved, networks: [team]}", 1)
	doc = strings.Replace(doc, "start: [builder, reviewer,", "start: [builder,", 1)
	write(t, filepath.Join(s.dir, "Reviewer"), strings.Replace(messageAgent, "echo", "docker-agent\nmodel: openai/gpt-5", 1))
	messageSetup(s, doc)
	dir := t.TempDir()
	exe := script(t, dir, "docker-agent", messageCLI)
	path := s.run("connection", "path")
	host := fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: reviewer, identity: app, role: review, providers: [{name: codex, account: main, model: openai/gpt-5}], networks: [team], mcp: {manager: [list, send]}}
`, exe, dir)
	write(t, path, strings.Replace(host, "networks: [team]", "networks: [other]", 1))
	if got := s.run("call", "builder", "manager.list", "{}"); got != "[]" {
		t.Fatal(got)
	}
	if r := s.task("reviewer", chatRequest("denied", "valid"), false); r.Error != "connection_denied" {
		t.Fatal(r)
	}
	write(t, path, strings.Replace(host, "[list, send]", "[list]", 1))
	if r := s.task("reviewer", chatRequest("missing-approval", "valid"), false); r.Error != "connection_denied" {
		t.Fatal(r)
	}
	write(t, path, host)
	contains(t, s.run("call", "builder", "manager.list", "{}"), "reviewer")
	if got := s.run("call", "builder", "manager.send", `{"actor":"reviewer","message":"secret question"}`); got != "secret answer" {
		t.Fatal(got)
	}
	ps := s.registry().Processes
	p := ps[len(ps)-1]
	if p.From != "builder" || p.ParentID != s.registry().Live("builder").ID || len(p.Access.MCP) != 0 || p.Status != "succeeded" {
		t.Fatal(p)
	}
	contains(t, s.run("logs", "reviewer"), "from=builder", "parent="+p.ParentID)
	contains(t, s.run("trace", p.RequestID), "builder", "└── reviewer", "1 delegated", p.ParentID)
	contains(t, s.run("stats", "--by", "workflow"), "builder", "WORKFLOW")
	run := func(id, code string) *driver.Cause {
		r := s.task("reviewer", fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":%q}}`, id, id), code == "")
		if r.Error != code || code == "" && string(r.Result) != `"secret answer"` {
			t.Fatal(r)
		}
		return r.Cause
	}
	run("allowed", "")
	run("wrong-server", "unexpected_tool")
	run("wrong-tool", "unexpected_tool")
	run("unfinished", "invalid_response")
	// A failure the engine reports for a call Manager's tool server never
	// failed has no word of Manager's own.
	if c := run("rejected", "tool_failed"); c == nil || *c != (driver.Cause{Reason: "unreported", Tool: "manager.list"}) {
		t.Fatal(c)
	}
	contains(t, s.run("stats", "reviewer"), "from=builder", "parent="+p.ParentID, "manager.list=3")
	if got := s.run("stats", "--json"); strings.Contains(got, "secret") || strings.Contains(got, "manager.other") {
		t.Fatal("unexpected tool name or content in usage")
	}
	write(t, path, strings.Replace(host, "networks: [team]", "networks: []", 1))
	if s.command(t.Context(), "call", "builder", "manager.send", `{"actor":"reviewer","message":"secret"}`).Run() == nil {
		t.Fatal("ignored revoked host network")
	}
	if _, err := os.Stat(filepath.Join(dir, "called")); err != nil {
		t.Fatal(err)
	}
	s.checkPrivate()
}

const messageCLI = engineStart + `
case "$input" in
  *"from Actor builder."*"secret question"*|*"secret question"*"from Actor builder."*)
    case "$config" in *toolsets*) exit 7;; esac
    touch "$DOCKER_AGENT_DATA_DIR/called";;
  *)
    case "$config" in *"__mcp"*"reviewer"*'"tools":["list","send"]'*'"type":"mcp"'*) ;; *) exit 8;; esac
    tool=list
    case "$input" in *wrong-server*) tool=outside.list;; *wrong-tool*) tool=other;; esac
    printf '{"type":"tool_call","tool_call":{"id":"a","function":{"name":"%s"}}}\n' "$tool"
    case "$input" in
      *unfinished*) ;;
      *rejected*) echo '{"type":"tool_call_response","tool_call_id":"a","result":{"isError":true}}';;
      *) echo '{"type":"tool_call_response","tool_call_id":"a","result":{"output":"private"}}';;
    esac;;
esac
echo '{"type":"agent_choice","content":"secret answer"}'
` + engineStop
