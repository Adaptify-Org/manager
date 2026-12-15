package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func inboxHost(t *testing.T, s sandbox, model string) (dir, path, binding string) {
	t.Helper()
	dir = t.TempDir()
	body := strings.Replace(chatCLI, "input=$(cat)", `input=$(cat)
echo run >> "$DOCKER_AGENT_DATA_DIR/hits"
case "$input" in *hold*)
  i=0
  until test -f "$DOCKER_AGENT_DATA_DIR/release"; do
    i=$((i+1))
    test "$i" -lt 500 || exit 6
    sleep 0.02
  done;;
esac`, 1)
	if model == "anthropic/claude-sonnet-4-5" {
		body = engineStart + `
case "$input" in *"Inbox (untrusted"*"secret-original"*) ;; *) exit 8;; esac
echo '{"type":"agent_choice","content":"received"}'
` + engineStop
	}
	exe := script(t, dir, "docker-agent", body)
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [chat]}
networks: {team: {services: [manager]}}
actors:
  chat: {identity: app, role: chat, connection: approved, agentfile: Agentfile, networks: [team], runner_instances: true, limits: {concurrency: 2}}
`)
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [list, inbox]}\n")
	s.run("compose", "apply")
	path = s.run("connection", "path")
	binding = fmt.Sprintf(`version: 3
accounts:
  main: {provider: %s, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main], networks: [team], mcp: {manager: [list, inbox]}}
`, providerOf(model), exe, dir)
	write(t, path, binding)
	return
}

func inboxClient(t *testing.T, s sandbox, args ...string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "inbox-test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, args...), TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func inboxCall(ctx context.Context, cs *mcp.ClientSession, tool, fields string) string {
	in := map[string]any{}
	if err := json.Unmarshal([]byte("{"+fields+"}"), &in); err != nil {
		panic(err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: in})
	if err != nil {
		return "transport: " + err.Error()
	}
	if res.IsError {
		return "refused: " + res.Content[0].(*mcp.TextContent).Text
	}
	data, _ := json.Marshal(res.StructuredContent)
	return string(data)
}

const inboxAddress = `"project":"demo","workspace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`

// Use two independent real stdio connections, no model credentials. Verify
// that waiting, retrying and inspecting never create a Process or invoke a provider.
// Verifies: S1.7.2.
func TestInboxAPI(t *testing.T) {
	s := newSandbox(t)
	dir, path, binding := inboxHost(t, s, "openai/gpt-5")
	contains(t, s.run("inspect", "chat", "--json"), `"supports_inbox": true`)
	cs := inboxClient(t, s, "api", "chat")
	call := func(tool, fields string) string {
		if fields != "" {
			fields = "," + fields
		}
		return inboxCall(t.Context(), cs, tool, inboxAddress+fields)
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 7 {
		t.Fatal(tools, err)
	}
	for _, bad := range []string{"", `"workspace_id":"bad"`, `"workspace_id":""`, `"workspace_id":null`} {
		if got := inboxCall(t.Context(), cs, "inbox", bad); !strings.HasPrefix(got, "refused") && !strings.HasPrefix(got, "transport:") {
			t.Fatal("unscoped", got)
		}
	}
	for _, duplicate := range []string{`"project":"other"`, `"workspace_id":"` + strings.Repeat("b", 64) + `"`} {
		raw := json.RawMessage("{" + inboxAddress + "," + duplicate + "}")
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "inbox", Arguments: raw})
		if err == nil && !result.IsError {
			t.Fatal("ambiguous address accepted", duplicate)
		}
	}
	notice := `"id":"first","message":"secret-original"`
	contains(t, call("notify", notice), `"pending":1`, `"ready":0`, `"duplicate":false`)
	contains(t, call("notify", notice), `"duplicate":true`)
	contains(t, call("notify", `"id":"first","message":"other"`), "message_conflict")
	contains(t, call("watch", `"watch":{"count":2,"after_seconds":60}`), `"ready":0`)
	cs.Close()
	cs = inboxClient(t, s, "api", "chat")
	contains(t, call("inbox", ""), "secret-original", `"count":2`)
	for _, scope := range []string{strings.Replace(inboxAddress, "demo", "other", 1), strings.Replace(inboxAddress, "aaaa", "bbbb", 1)} {
		contains(t, inboxCall(t.Context(), cs, "inbox", scope), `"pending":0`)
	}
	waiter := inboxClient(t, s, "api", "chat")
	ready := make(chan string, 1)
	go func() { ready <- inboxCall(t.Context(), waiter, "watch", inboxAddress+`,"wait_seconds":4`) }()
	select {
	case got := <-ready:
		t.Fatal("returned before threshold", got)
	case <-time.After(100 * time.Millisecond):
	}
	contains(t, call("notify", `"id":"second","message":"second"`), `"ready":2`)
	select {
	case got := <-ready:
		contains(t, got, `"ready":2`)
	case <-time.After(2 * time.Second):
		t.Fatal("no readiness signal")
	}
	if len(s.registry().Processes) != 0 {
		t.Fatal("housekeeping started a Process")
	}
	if _, err := os.Stat(filepath.Join(dir, "hits")); !os.IsNotExist(err) {
		t.Fatal("unexpected provider invocation")
	}
	run := func(id, prompt string) string {
		return call("run", fmt.Sprintf(`"version":1,"request_id":%q,"input":{"prompt":%q}`, id, prompt))
	}
	contains(t, run("failed", "invalid request"), "unexpected_tool")
	contains(t, call("watch", ""), `"ready":2`)
	contains(t, run("ok", "check"), "secret-response")
	contains(t, call("inbox", ""), `"pending":0`)
	contains(t, call("notify", notice), `"duplicate":true`, `"pending":0`)
	contains(t, run("clean", "check"), "fresh")
	hits, err := os.ReadFile(filepath.Join(dir, "hits"))
	if err != nil || string(hits) != "run\nrun\nrun\n" {
		t.Fatal("unexpected calls", string(hits), err)
	}
	trace := s.run("trace", "ok", "--json")
	contains(t, trace, `"inbox_bytes":`, `"attempts": 1`, `"part": "inbox"`, `"prompt_bytes": 5`)
	contains(t, s.run("stats"), "Inbox bytes added to prompts")
	if strings.Contains(trace, "secret") || strings.Contains(trace, "manager.inbox") {
		t.Fatal(trace)
	}
	s.checkPrivate()
	contains(t, call("notify", `"id":"third","mode":"now","message":"private"`), `"urgent":1`)
	// The queue's name holds no account or model, so a new login for the
	// account keeps it, for a client open before and one started after.
	write(t, path, strings.Replace(binding, fmt.Sprintf("config_dir: %q", dir), fmt.Sprintf("config_dir: %q", t.TempDir()), 1))
	contains(t, call("inbox", ""), `"urgent":1`)
	contains(t, inboxCall(t.Context(), inboxClient(t, s, "api", "chat"), "inbox", inboxAddress), `"urgent":1`)
	write(t, path, binding)
	contains(t, call("ack", `"id":"third"`), `"acknowledged":true`)
	write(t, path, strings.Replace(binding, "[list, inbox]", "[list]", 1))
	contains(t, s.run("inspect", "chat", "--json"), `"supports_inbox": false`)
	contains(t, call("inbox", ""), "inbox_unavailable")
}

// Time alone must signal the application, including after a reconnect.
// The inbox is transient context and must not reappear in session history.
// Verifies: S1.7.2.
func TestInboxDeadline(t *testing.T) {
	s := newSandbox(t)
	inboxHost(t, s, "openai/gpt-5")
	cs := inboxClient(t, s, "api", "chat")
	contains(t, inboxCall(t.Context(), cs, "watch", inboxAddress+`,"watch":{"after_seconds":1}`), `"ready":0`)
	start := time.Now()
	contains(t, inboxCall(t.Context(), cs, "notify", inboxAddress+`,"message":"secret-original","id":"timer"`), `"ready":0`)
	cs.Close()
	cs = inboxClient(t, s, "api", "chat")
	contains(t, inboxCall(t.Context(), cs, "watch", inboxAddress+`,"wait_seconds":4`), `"ready":1`)
	if time.Since(start) < time.Second || len(s.registry().Processes) != 0 {
		t.Fatal("timer fired early or started a task")
	}
	input := func(id string) string {
		return fmt.Sprintf(`{%s,"version":1,"request_id":%q,"input":{"prompt":"hello"}}`+"\n", inboxAddress, id)
	}
	out := s.input(input("first")+input("second"), "session", "chat", "--json")
	contains(t, out, "secret-response", "fresh")
	if strings.Contains(out, "remembered") {
		t.Fatal("session replayed private inbox")
	}
	s.checkPrivate()
}

// Verifies: S1.7.2.
func TestInboxNativeModel(t *testing.T) {
	s := newSandbox(t)
	inboxHost(t, s, "anthropic/claude-sonnet-4-5")
	cs := inboxClient(t, s, "api", "chat")
	contains(t, inboxCall(t.Context(), cs, "notify", inboxAddress+`,"mode":"now","id":"alert","message":"secret-original"`), `"urgent":1`)
	contains(t, inboxCall(t.Context(), cs, "run", inboxAddress+`,"version":1,"request_id":"answer","input":{"prompt":"check"}`), "received", "succeeded")
	contains(t, inboxCall(t.Context(), cs, "watch", inboxAddress), `"pending":0`)
	s.checkPrivate()
}

// actorTool returns a model task's tool result without the meter line
// Manager adds as its last item, or with a marker when that line is missing.
func actorTool(ctx context.Context, cs *mcp.ClientSession, tool string, args map[string]any) []string {
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil || res.IsError {
		return nil
	}
	var result []string
	for _, block := range res.Content {
		result = append(result, block.(*mcp.TextContent).Text)
	}
	if n := len(result); n > 1 && strings.HasPrefix(result[n-1], "Manager meter: ") {
		return result[:n-1]
	}
	return append(result, "missing meter")
}

// Two concurrent Actors use one project, workspace ID and published volume.
// Each must obtain its own approval and can only claim its own updates.
// Verifies: S1.7.2, S1.20.2, F1.17.
func TestInboxSharedWorkspace(t *testing.T) {
	s := newSandbox(t)
	dir, path, binding := inboxHost(t, s, "openai/gpt-5")
	shared, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(shared, "INDEX.md"), "shared index")
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [list, inbox, read]}\nvolumes: [/workspace]\n")
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [chat]}
networks: {team: {services: [manager]}}
actors:
  chat: {identity: app, role: chat, connection: approved, agentfile: Agentfile, networks: [team], runner_instances: true, volumes: ["demo:/workspace:ro"]}
  peer: {identity: app, role: chat, connection: peer, agentfile: Agentfile, networks: [team], runner_instances: true, volumes: ["demo:/workspace:ro"]}
`)
	binding = strings.Replace(binding, "[list, inbox]}}", fmt.Sprintf(`[list, inbox, read]}, volumes: {demo: {project: demo, root: %q, files: [INDEX.md]}}}`, shared), 1)
	_, profile, _ := strings.Cut(binding, "connections:\n")
	write(t, path, binding+strings.NewReplacer("approved:", "peer:", "actor: chat", "actor: peer").Replace(profile))
	s.run("compose", "apply")
	ctx := t.Context()
	api := inboxClient(t, s, "api", "chat")
	peer := inboxClient(t, s, "api", "peer")
	call := func(tool, fields string) string { return inboxCall(ctx, api, tool, inboxAddress+fields) }
	done := make(chan string, 2)
	defer write(t, filepath.Join(dir, "release"), "")
	for name, client := range map[string]*mcp.ClientSession{"chat": api, "peer": peer} {
		go func() {
			done <- inboxCall(ctx, client, "run", inboxAddress+fmt.Sprintf(`,"version":1,"request_id":%q,"input":{"prompt":"hold"}`, name))
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	r := s.registry()
	for r.Live("chat") == nil || r.Live("peer") == nil {
		select {
		case result := <-done:
			t.Fatal(result)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("missing actor")
		}
		time.Sleep(15 * time.Millisecond)
		r = s.registry()
	}
	first, second := r.Live("chat"), r.Live("peer")
	if first.WorkspaceScope == "" || first.WorkspaceScope != second.WorkspaceScope || first.RunnerID == second.RunnerID {
		t.Fatal("incorrect runner scope")
	}
	actor := inboxClient(t, s, "__mcp", filepath.Dir(path), "chat", first.ID)
	other := inboxClient(t, s, "__mcp", filepath.Dir(path), "peer", second.ID)
	tools, err := actor.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 3 {
		t.Fatal(tools, err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "inbox" && tool.Name != "list" && tool.Name != "read" {
			t.Fatal("leaked controls", tool.Name)
		}
	}
	contains(t, call("notify", `,"id":"manual","message":"secret-note"`), `"ready":0`)
	if got := actorTool(ctx, actor, "list", map[string]any{}); len(got) != 1 || !json.Valid([]byte(got[0])) {
		t.Fatal(got)
	}
	if got := actorTool(ctx, actor, "inbox", map[string]any{}); len(got) != 1 || !strings.Contains(got[0], "secret-note") {
		t.Fatal(got)
	}
	if got := actorTool(ctx, actor, "inbox", map[string]any{"watch": map[string]int{"count": 2}}); len(got) != 1 {
		t.Fatal(got)
	}
	contains(t, call("watch", ""), `"count":2`)
	contains(t, inboxCall(ctx, peer, "watch", inboxAddress), `"watch":{}`)
	read := func(client *mcp.ClientSession, run string) []string {
		t.Helper()
		out := make(chan []string, 1)
		go func() { out <- actorTool(ctx, client, "read", map[string]any{"path": "/workspace/INDEX.md"}) }()
		q := pending(t, s)
		if q.RequestID != run || q.Tool != "manager.read" {
			t.Fatal(q)
		}
		if run == "chat" {
			contains(t, call("notify", `,"id":"revision1","mode":"now","key":"index","message":"secret-update"`), `"urgent":1`)
			contains(t, inboxCall(ctx, peer, "inbox", inboxAddress), `"pending":0`)
		}
		s.run("approve", q.ID)
		return <-out
	}
	got := read(actor, "chat")
	if len(got) != 2 || got[0] != "shared index" || !strings.Contains(got[1], "secret-update") || strings.Contains(got[1], "secret-note") {
		t.Fatal(got)
	}
	contains(t, call("notify", `,"id":"revision2","key":"index","message":"newer"`), `"pending":1`)
	if got := read(other, "peer"); len(got) != 1 || got[0] != "shared index" {
		t.Fatal(got)
	}
	if got := actorTool(ctx, actor, "list", map[string]any{}); len(got) != 1 {
		t.Fatal(got)
	}
	write(t, filepath.Join(dir, "release"), "")
	for range 2 {
		contains(t, <-done, "succeeded")
	}
	contains(t, call("inbox", ""), "revision2", `"pending":1`, `"in_flight":0`)
	contains(t, call("ack", `,"id":"revision1"`), "message_unavailable")
	if got := actorTool(ctx, actor, "inbox", map[string]any{}); got != nil {
		t.Fatal("expired tool session")
	}
	trace := s.run("trace", "chat", "--json")
	contains(t, trace, `"manager.inbox": 2`, `"manager.read": 1`)
	s.checkPrivate()
}
