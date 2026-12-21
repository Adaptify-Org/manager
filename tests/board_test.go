package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/runtime"
)

func boardHost(t *testing.T, s sandbox) (string, string, string) {
	t.Helper()
	dir, path, binding := inboxHost(t, s, "openai/gpt-5")
	// One board shared by the default Freehand workflow and a Direct peer.
	const model = "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [list, inbox, board]}\n"
	write(t, filepath.Join(s.dir, "Agentfile"), model)
	write(t, filepath.Join(s.dir, "Direct"), model+"workflow: direct\n")
	write(t, filepath.Join(s.dir, "Reviewer"), "version: 1\ndriver: docker-agent\nmodel: anthropic/claude-sonnet-4-5\npermissions: [mcp.call]\nmcp: {manager: [inbox, board]}\n")
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [chat]}
networks: {team: {services: [manager]}, extra: {services: [manager]}}
actors:
  chat: {identity: app, role: chat, connection: approved, agentfile: Agentfile, networks: [team], instances: true}
  peer: {identity: app, role: chat, connection: peer, agentfile: Direct, networks: [team], instances: true}
  reviewer: {identity: app, role: chat, connection: reviewer, agentfile: Reviewer, networks: [team], instances: true}
  bridge: {identity: app, role: chat, connection: bridge, agentfile: Agentfile, networks: [extra, team]}
`)
	binding = strings.ReplaceAll(binding, "[list, inbox]", "[list, inbox, board]")
	_, profile, _ := strings.Cut(binding, "connections:\n")
	binding += strings.NewReplacer("approved:", "peer:", "actor: chat", "actor: peer").Replace(profile)
	binding += strings.NewReplacer("approved:", "bridge:", "actor: chat", "actor: bridge", "[team]", "[team, extra]").Replace(profile)
	reviewerDir := t.TempDir()
	reviewer := script(t, reviewerDir, "docker-agent", engineStart+`
case "$config" in *"note-00"*) exit 7;; *'"board"'*) ;; *) exit 8;; esac
case "$input" in *"Inbox (untrusted"*"finding runtime chat"*"note-00"*) ;; *) exit 10;; esac
echo '{"type":"agent_choice","content":"received finding"}'
`+engineStop)
	binding = strings.Replace(binding, "connections:\n", fmt.Sprintf("  reviewer: {provider: anthropic, driver: docker-agent, executable: %q, config_dir: %q}\nconnections:\n", reviewer, reviewerDir), 1)
	binding += `  reviewer: {actor: reviewer, identity: app, role: chat, accounts: [reviewer], networks: [team], mcp: {manager: [inbox, board]}}
`
	write(t, path, binding)
	s.run("compose", "apply")
	return dir, path, binding
}

func holdBoardPair(t *testing.T, s sandbox, dir string, api, peer *mcp.ClientSession) (runtime.Registry, <-chan string) {
	t.Helper()
	ctx := t.Context()
	done := make(chan string, 2)
	t.Cleanup(func() { write(t, filepath.Join(dir, "release"), "") })
	for name, client := range map[string]*mcp.ClientSession{"chat": api, "peer": peer} {
		go func() {
			done <- inboxCall(ctx, client, "run", inboxAddress+fmt.Sprintf(`,"version":1,"request_id":%q,"scope":"runtime/claims","input":{"prompt":"hold"}`, name))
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
			t.Fatal("no live claims")
		}
		time.Sleep(15 * time.Millisecond)
		r = s.registry()
	}
	return r, done
}

// Two simultaneous live Processes can share a claim. Only the publisher's
// identity is used, and only the subscribed Actor receives the changes.
// Verifies: S1.7.3, S1.7.2.
func TestBoardSharedWorkspace(t *testing.T) {
	s := newSandbox(t)
	dir, path, binding := boardHost(t, s)
	ctx := t.Context()
	id := strings.Repeat("a", 64)
	contains(t, s.run("inspect", "chat", "--json"), `"supports_board": true`)
	api := inboxClient(t, s, "api", "chat")
	peer := inboxClient(t, s, "api", "peer")
	call := func(tool, fields string) string { return inboxCall(ctx, peer, tool, inboxAddress+fields) }
	contains(t, call("board", `,"watch":"runtime"`), `"claims":[]`, `"watching":"runtime"`)
	contains(t, call("notify", `,"id":"board.1","message":"ordinary"`), `"pending":1`)
	contains(t, call("ack", `,"id":"board.1"`), `"acknowledged":true`)
	contains(t, call("watch", `,"watch":{"topic":"board","count":2}`), `"pending":0`)
	if len(s.registry().Processes) != 0 {
		t.Fatal("board access started a Process")
	}
	r, done := holdBoardPair(t, s, dir, api, peer)
	first, second := r.Live("chat"), r.Live("peer")
	actor := inboxClient(t, s, "__mcp", filepath.Dir(path), "chat", first.ID)
	reader := inboxClient(t, s, "__mcp", filepath.Dir(path), "peer", second.ID)
	contains(t, s.run("board", "peer", "demo", id), "2 active claims", "runtime/claims", "chat", "peer", first.ID, second.ID)
	contains(t, call("board", ""), first.InstanceID, second.InstanceID)
	contains(t, call("inbox", ""), `"pending":1`, `"ready":0`, "claim runtime/claims chat")
	contains(t, s.run("board", "bridge", "demo", id, "--json"), `"claims": []`)
	for _, addr := range []string{strings.Replace(inboxAddress, "demo", "other", 1), strings.Replace(inboxAddress, "aaaa", "bbbb", 1)} {
		contains(t, inboxCall(ctx, api, "board", addr), `"claims":[]`)
	}
	for _, args := range []map[string]any{
		{"actor": "peer", "finding": "spoof"},
		{"scope": "other", "finding": "spoof"},
		{"workspace_id": id, "finding": "spoof"},
		{"finding": "ambiguous", "trail": "two"},
		{"watch": "../private"},
		{"focus": ""},
		{"focus": "../private"},
		{"focus": "runtime", "watch": "."},
		{"focus": "runtime", "finding": "not a read"},
		{"focus": "runtime", "reserve": "runtime/claims"},
	} {
		if got := actorTool(ctx, actor, "board", args); got != nil {
			t.Fatal("accepted", args, got)
		}
	}
	wait := make(chan string, 1)
	go func() { wait <- call("watch", `,"wait_seconds":4`) }()
	select {
	case got := <-wait:
		t.Fatal("woke early", got)
	case <-time.After(100 * time.Millisecond):
	}
	got := actorTool(ctx, actor, "board", map[string]any{"finding": "secret-original"})
	if len(got) != 1 {
		t.Fatal(got)
	}
	contains(t, got[0], `"actor":"chat"`, first.ID, `"kind":"finding"`)
	select {
	case got := <-wait:
		contains(t, got, `"ready":2`, `"urgent":0`)
	case <-time.After(2500 * time.Millisecond):
		t.Fatal("board change did not signal the waiting application")
	}
	got = actorTool(ctx, reader, "list", map[string]any{})
	if len(got) != 2 {
		t.Fatal(got)
	}
	contains(t, got[1], "Inbox (untrusted", "secret-original", "claim runtime/claims chat")
	if got := actorTool(ctx, actor, "board", map[string]any{"trail": "no matching input"}); len(got) != 1 {
		t.Fatal(got)
	}
	got = actorTool(ctx, reader, "board", map[string]any{"watch": "runtime/claims"})
	if len(got) != 1 {
		t.Fatal(got)
	}
	contains(t, got[0], `"own_scope":"runtime/claims"`, `"watching":"runtime/claims"`, "secret-original", "no matching input")
	focused := actorTool(ctx, reader, "board", map[string]any{"focus": "runtime/claims/other"})
	if len(focused) != 1 {
		t.Fatal(focused)
	}
	contains(t, focused[0], `"claims":[]`, `"notes":[]`, `"watching":"runtime/claims"`, `"own_scope":"runtime/claims"`)
	full := actorTool(ctx, reader, "board", map[string]any{})
	if len(full) != 1 || full[0] != got[0] {
		t.Fatal("focus changed the full snapshot or subscription", full)
	}
	contains(t, inboxCall(ctx, api, "inbox", inboxAddress), `"pending":0`)
	write(t, path, strings.Replace(binding, "[list, inbox, board]", "[list, inbox]", 1))
	if got := actorTool(ctx, actor, "board", map[string]any{}); got != nil {
		t.Fatal("revoked profile retained access")
	}
	contains(t, inboxCall(ctx, api, "board", inboxAddress), "inbox_unavailable")
	write(t, path, binding)
	write(t, filepath.Join(dir, "release"), "")
	for range 2 {
		contains(t, <-done, "succeeded")
	}
	if got := actorTool(ctx, actor, "board", map[string]any{"finding": "too late"}); got != nil {
		t.Fatal("expired sender")
	}
	peer.Close()
	peer = inboxClient(t, s, "api", "peer")
	contains(t, call("board", ""), `"claims":[]`, "secret-original", "no matching input", `"watching":"runtime/claims"`)
	contains(t, call("inbox", ""), `"ready":2`, "no matching input", "released runtime/claims chat")
	contains(t, call("board", `,"watch":""`), `"claims":[]`)
	contains(t, inboxCall(ctx, api, "run", inboxAddress+`,"version":1,"request_id":"fail","scope":"runtime/claims","input":{"prompt":"invalid request"}`), "unexpected_tool")
	contains(t, call("inbox", ""), `"pending":2`)
	contains(t, s.run("board", "peer", "demo", id), "0 active claims", "trail", "failed", "secret-original")
	contains(t, s.run("board", "bridge", "demo", id, "--json"), `"notes": []`)
	for _, history := range []string{s.run("list"), s.run("trace", "chat", "--json"), s.run("logs", "chat")} {
		if strings.Contains(history, "secret-original") || strings.Contains(history, "runtime/claims") || strings.Contains(history, "no matching input") {
			t.Fatal("board text in telemetry")
		}
	}
	contains(t, s.run("trace", "chat", "--json"), `"manager.board"`)
	if hits, err := os.ReadFile(filepath.Join(dir, "hits")); err != nil || string(hits) != "run\nrun\nrun\n" {
		t.Fatal("unexpected provider calls", string(hits), err)
	}
}

// A waiting application's urgent update takes the available space before
// a backlog of board changes. The next reviewer request receives a peer
// finding as untrusted input even when the backlog exceeds the inbox cap.
// Verifies: S1.7.3, S1.7.2.
func TestBoardUrgency(t *testing.T) {
	s := newSandbox(t)
	dir, path, _ := boardHost(t, s)
	ctx := t.Context()
	api := inboxClient(t, s, "api", "chat")
	peer := inboxClient(t, s, "api", "reviewer")
	contains(t, inboxCall(ctx, peer, "board", inboxAddress+`,"watch":"."`), `"watching":"."`)
	done := make(chan string, 1)
	defer write(t, filepath.Join(dir, "release"), "")
	go func() {
		done <- inboxCall(ctx, api, "run", inboxAddress+`,"version":1,"request_id":"burst","scope":"runtime","input":{"prompt":"hold"}`)
	}()
	deadline := time.Now().Add(5 * time.Second)
	r := s.registry()
	for r.Live("chat") == nil {
		if time.Now().After(deadline) {
			t.Fatal("missing publisher")
		}
		time.Sleep(15 * time.Millisecond)
		r = s.registry()
	}
	writer := inboxClient(t, s, "__mcp", filepath.Dir(path), "chat", r.Live("chat").ID)
	for i := range 20 {
		text := fmt.Sprintf("note-%02d %s", i, strings.Repeat("x", 490))
		if got := actorTool(ctx, writer, "board", map[string]any{"finding": text}); len(got) != 1 {
			t.Fatal(got)
		}
	}
	write(t, filepath.Join(dir, "release"), "")
	contains(t, <-done, "succeeded")
	urgent := `,"id":"urgent","mode":"now","message":"` + strings.Repeat("y", 1024) + `"`
	contains(t, inboxCall(ctx, peer, "notify", inboxAddress+urgent), `"urgent":1`, `"ready":1`)
	pending := inboxCall(ctx, peer, "inbox", inboxAddress)
	if !strings.Contains(pending, "note-00") || strings.Contains(pending, "note-19") {
		t.Fatal("expected a partial backlog")
	}
	contains(t, inboxCall(ctx, peer, "watch", inboxAddress+`,"watch":{"count":1}`), `"urgent":1`)
	contains(t, inboxCall(ctx, peer, "run", inboxAddress+`,"version":1,"request_id":"drain","input":{"prompt":"check"}`), "succeeded", "received finding")
	contains(t, inboxCall(ctx, peer, "inbox", inboxAddress), "note-19", "released runtime chat")
}

// An omitted opt-in, an ambiguous scope or an incomplete address must
// never silently start an untracked turn.
// Verifies: S1.7.3.
func TestBoardAdmission(t *testing.T) {
	s := newSandbox(t)
	_, path, binding := boardHost(t, s)
	const fields = `"version":1,"request_id":"check","input":{"prompt":"check"}`
	request := func(address, scope string) string { return "{" + fields + "," + address + `,"scope":` + scope + "}" }
	if got := s.task("chat", request(inboxAddress+`,"project":"other"`, `"x"`), false); got.Error != "invalid_request" {
		t.Fatal("accepted duplicate project", got)
	}
	for _, scope := range []string{`"../x"`, `"/x"`, `""`, `null`, `"x//z"`, `"x","scope":"y"`} {
		if got := s.task("chat", request(inboxAddress, scope), false); got.Error != "invalid_request" {
			t.Fatal(scope, got)
		}
	}
	for _, addr := range []string{`"project":"demo"`, `"workspace_id":"` + strings.Repeat("a", 64) + `"`} {
		if got := s.task("bridge", request(addr, `"x"`), false); got.Error != "board_unavailable" {
			t.Fatal(got)
		}
	}
	write(t, path, strings.ReplaceAll(binding, "[list, inbox, board]", "[list, inbox]"))
	contains(t, s.run("inspect", "chat", "--json"), `"supports_board": false`)
	if got := s.task("chat", request(inboxAddress, `"x"`), false); got.Error != "board_unavailable" {
		t.Fatal(got)
	}
	if len(s.registry().Processes) != 0 {
		t.Fatal("admitted a refused task")
	}
	write(t, path, binding)
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [board]}\n")
	if out, err := s.command(t.Context(), "compose", "check").CombinedOutput(); err == nil || !strings.Contains(string(out), "requires manager.inbox") {
		t.Fatal(string(out), err)
	}
}

// Two independent MCP servers race for an exact label. The winner can hand
// it off without releasing the original advisory claim.
// Verifies: S1.7.3.
func TestBoardReservationRace(t *testing.T) {
	s := newSandbox(t)
	dir, path, _ := boardHost(t, s)
	ctx := t.Context()
	api := inboxClient(t, s, "api", "chat")
	peer := inboxClient(t, s, "api", "peer")
	observer := inboxClient(t, s, "api", "reviewer")
	r, done := holdBoardPair(t, s, dir, api, peer)
	const label = "runtime/claims/implementation"
	contains(t, inboxCall(ctx, observer, "board", inboxAddress+`,"watch":"`+label+`"`), `"watching":"`+label+`"`)
	actors := []string{"chat", "peer"}
	clients := make([]*mcp.ClientSession, 2)
	for i, name := range actors {
		clients[i] = inboxClient(t, s, "__mcp", filepath.Dir(path), name, r.Live(name).ID)
	}
	call := func(i int, field string) []string {
		return actorTool(ctx, clients[i], "board", map[string]any{field: label})
	}
	type attempt struct {
		index  int
		result *mcp.CallToolResult
		err    error
	}
	results := make(chan attempt, len(clients))
	for i, client := range clients {
		go func() {
			res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "board", Arguments: map[string]any{"reserve": label}})
			results <- attempt{i, res, err}
		}()
	}
	winner, loser := -1, -1
	for range clients {
		a := <-results
		if a.err != nil {
			t.Fatal(a.err)
		}
		msg := a.result.Content[0].(*mcp.TextContent).Text
		if a.result.IsError {
			contains(t, msg, "scope_busy")
			loser = a.index
		} else {
			contains(t, msg, `"kind":"reserved"`, r.Live(actors[a.index]).ID)
			winner = a.index
		}
	}
	if winner < 0 || loser < 0 {
		t.Fatal("expected exactly one winner")
	}
	view := inboxCall(ctx, observer, "board", inboxAddress)
	contains(t, view, `"reservations":[`, `"scope":"`+label+`"`)
	contains(t, s.run("board", "reviewer", "demo", strings.Repeat("a", 64)), "2 active claims", label, "reserved")
	if call(loser, "release") != nil || len(call(winner, "reserve")) != 1 {
		t.Fatal("peer released another process's label or retry failed")
	}
	if len(call(winner, "release")) != 1 || len(call(loser, "reserve")) != 1 || call(winner, "release") != nil {
		t.Fatal("failed to protect reservation during handoff")
	}
	write(t, filepath.Join(dir, "release"), "")
	for range 2 {
		contains(t, <-done, "succeeded")
	}
	if got := inboxCall(ctx, observer, "board", inboxAddress); !strings.Contains(got, `"claims":[]`) || strings.Contains(got, `"reservations"`) {
		t.Fatal(got)
	}
	updates := inboxCall(ctx, observer, "inbox", inboxAddress)
	contains(t, updates, `"pending":4`)
	for _, name := range actors {
		contains(t, updates, "reserved "+label+" "+name, "unreserved "+label+" "+name)
	}
}

// Verifies: S1.7.4.
func TestBoardUserNeeds(t *testing.T) {
	s := newSandbox(t)
	dir, path, _ := boardHost(t, s)
	ctx := t.Context()
	id := strings.Repeat("a", 64)
	user := func(action, target, text string) string {
		t.Helper()
		cmd := s.command(ctx, "board", "chat", "demo", id, action, target)
		cmd.Stdin = strings.NewReader(text + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return strings.TrimSpace(string(out))
	}
	ask := user("need", "runtime/claims", "secret-question")
	question := strings.TrimPrefix(ask, "need ")
	if question == ask || question == "" || strings.Contains(ask, "secret-question") || len(s.registry().Processes) != 0 {
		t.Fatal(ask)
	}
	contains(t, s.run("board", "chat", "demo", id, "needs"), "1 open needs", question, "@user", "secret-question")
	if out := s.run("board", "bridge", "demo", id, "needs", "--json"); out != "[]" {
		t.Fatal(out)
	}
	api, peer := inboxClient(t, s, "api", "chat"), inboxClient(t, s, "api", "peer")
	r, done := holdBoardPair(t, s, dir, api, peer)
	actor := inboxClient(t, s, "__mcp", filepath.Dir(path), "chat", r.Live("chat").ID)
	call := func(args map[string]any) []string { return actorTool(ctx, actor, "board", args) }
	for _, bad := range []map[string]any{{"resolve": question}, {"need": "spoof", "actor": "@user"}, {"answer": map[string]string{"id": question, "text": "spoof", "actor": "@user"}}, {"need": "mixed", "watch": "."}} {
		if got := call(bad); got != nil {
			t.Fatal(bad, got)
		}
	}
	if got := call(map[string]any{"answer": map[string]string{"id": question, "text": "secret-evidence"}}); len(got) != 1 {
		t.Fatal(got)
	}
	contains(t, s.run("board", "peer", "demo", id, "needs"), "secret-evidence", "chat", question)
	if user("resolve", question, "") != "resolved "+question {
		t.Fatal("resolve failed")
	}
	req := call(map[string]any{"need": "Which behavior should we keep?"})
	var mark struct {
		ID string `json:"need_id"`
	}
	if len(req) != 1 || json.Unmarshal([]byte(req[0]), &mark) != nil || mark.ID == "" {
		t.Fatal(req)
	}
	write(t, filepath.Join(dir, "release"), "")
	for range 2 {
		contains(t, <-done, "succeeded")
	}
	contains(t, inboxCall(ctx, peer, "board", inboxAddress+`,"watch":"runtime"`), mark.ID)
	if user("answer", mark.ID, "secret-choice") != "answer "+mark.ID {
		t.Fatal("reply failed")
	}
	contains(t, inboxCall(ctx, peer, "inbox", inboxAddress), "answer runtime/claims @user #"+mark.ID, "secret-choice")
	contains(t, s.run("board", "chat", "demo", id, "needs", "--json"), `"actor": "@user"`, "secret-choice")
	if got := s.run("list"); strings.Contains(got, "secret-") || len(s.registry().Processes) != 2 {
		t.Fatal("unexpected history or model turn")
	}
}

// Two independent workers see an operator goal; only one can take it at a
// time. A handoff carries evidence, never authority or the first prompt.
func TestBoardGoalHandoff(t *testing.T) {
	s := newSandbox(t)
	dir, path, _ := boardHost(t, s)
	ctx := t.Context()
	id := strings.Repeat("a", 64)
	out := s.input("Check recovery\n", "board", "chat", "demo", id, "goal", "runtime/claims/retry")
	goal, ok := strings.CutPrefix(out, "goal ")
	if !ok || len(goal) != 12 || len(s.registry().Processes) != 0 {
		t.Fatal(out)
	}
	if got := s.run("board", "bridge", "demo", id, "goals", "--json"); got != "[]" {
		t.Fatal(got)
	}
	api, peer := inboxClient(t, s, "api", "chat"), inboxClient(t, s, "api", "peer")
	r, done := holdBoardPair(t, s, dir, api, peer)
	a := inboxClient(t, s, "__mcp", filepath.Dir(path), "chat", r.Live("chat").ID)
	b := inboxClient(t, s, "__mcp", filepath.Dir(path), "peer", r.Live("peer").ID)
	call := func(client *mcp.ClientSession, key string, value any) string {
		t.Helper()
		got := actorTool(ctx, client, "board", map[string]any{key: value})
		if len(got) != 1 {
			t.Fatal(key, got)
		}
		return got[0]
	}
	contains(t, call(a, "focus", "runtime/claims/retry"), goal, "Check recovery")
	contains(t, call(a, "take", goal), `"actor":"chat"`)
	if got := actorTool(ctx, b, "board", map[string]any{"take": goal}); got != nil {
		t.Fatal("double take", got)
	}
	contains(t, call(a, "trail", "No result from retry"), goal)
	contains(t, call(a, "drop", goal), goal)
	contains(t, call(b, "take", goal), `"actor":"peer"`)
	contains(t, call(b, "goal", map[string]string{"text": "Verify replay", "parent": goal}), `"parent":"`+goal+`"`)
	contains(t, call(b, "finding", "Resume from checkpoint"), goal)
	write(t, filepath.Join(dir, "release"), "")
	for range 2 {
		contains(t, <-done, "succeeded")
	}
	got := s.run("board", "chat", "demo", id, "goals", "--json")
	contains(t, got, "Verify replay", "Resume from checkpoint", "No result from retry", `"state": "open"`)
	if strings.Contains(got, `"holder"`) {
		t.Fatal("stale goal holder", got)
	}
	contains(t, s.run("board", "chat", "demo", id, "done", goal), "done "+goal)
	contains(t, s.run("board", "peer", "demo", id, "goals"), "done", "Resume from checkpoint")
}
