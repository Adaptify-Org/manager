package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A model task sees its own measured usage and time as the last item of
// each Manager tool result. Unreported values stay out of the line, and
// the line never enters Manager's own records.
// Verifies: F1.22.
func TestActorMeter(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s := newSandbox(t)
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, agentfile: Runner, connection: work, networks: [team]}\n", 1)
	write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [list]}\n")
	messageSetup(s, doc)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  work: {actor: runner, identity: app, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}], networks: [team], mcp: {manager: [list]}}
`, exe, dir))
	res := s.task("runner", `{"version":1,"request_id":"meter","input":{"prompt":"show meter"}}`, true)
	var seen string
	if err := json.Unmarshal(res.Result, &seen); err != nil {
		t.Fatal(res)
	}
	before, after, _ := strings.Cut(seen, "\n")
	if !regexp.MustCompile(`^Manager meter: \d+s elapsed, 1m[0-5]\ds left$`).MatchString(before) ||
		!regexp.MustCompile(`^Manager meter: 1 model call, context 18\.2K of 200K, 41\.5K tokens \(36K cached\), est \$0\.0412, \d+s elapsed, 1m[0-5]\ds left$`).MatchString(after) {
		t.Fatal(seen)
	}
	if strings.Contains(s.run("list")+s.run("events", "--process", res.ProcessID, "--json"), "Manager meter") {
		t.Fatal("the meter left the tool results")
	}
}

// A task on an Actor kept online calls Manager from its own session
// directory, so its meter shows that task's numbers, never the Agent's.
// Verifies: F1.22.
func TestResidentMeter(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	test, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [list]}\n")
	exe := script(t, dir, "docker-agent", fmt.Sprintf(`if test "$*" = version; then exit 0; fi
exec "%s" -test.run=^TestResidentEndpoint$ -- "$@"`, test))
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}], networks: [team], mcp: {manager: [list]}}
`, exe, dir))
	write(t, filepath.Join(s.dir, "compose.yaml"), lifetimeTeam(""))
	s.run("compose", "apply")
	s.run("up")
	worker := s.registry().Live("chat")
	if worker == nil || !worker.Resident() {
		t.Fatal("expected a live Agent")
	}
	res := s.task("chat", residentRequest("meter"), true)
	var seen string
	if err := json.Unmarshal(res.Result, &seen); err != nil || res.ProcessID == worker.ID {
		t.Fatal(res)
	}
	before, after, _ := strings.Cut(seen, "\n")
	if !regexp.MustCompile(`^Manager meter: \d+s elapsed, \d+m\d\ds left$`).MatchString(before) ||
		!regexp.MustCompile(`^Manager meter: 1 model call, context 18\.2K of 200K, 41\.5K tokens \(36K cached\), est \$0\.0412, \d+s elapsed, \d+m\d\ds left$`).MatchString(after) {
		t.Fatal(seen)
	}
}

// residentMeter stands in for Docker Agent inside TestResidentEndpoint. It
// starts the session's Manager MCP server in the session directory and
// calls list before and after reporting one model call. As Usage.report
// counts it, input holds the 36K cache reads and 1K cache writes.
func residentMeter(ctx context.Context, w http.ResponseWriter, teams, wd string) string {
	var doc struct {
		Agents map[string]struct {
			Toolsets []struct {
				Command string
				Args    []string
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(teams, "codex-tools.yaml"))
	if err != nil || json.Unmarshal(data, &doc) != nil || len(doc.Agents["root"].Toolsets) != 1 {
		return "no toolset"
	}
	set := doc.Agents["root"].Toolsets[0]
	cmd := exec.Command(set.Command, set.Args...)
	cmd.Dir = wd
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "engine", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return "no connection"
	}
	defer cs.Close()
	meter := func(want string) string {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list"})
			if err != nil || res.IsError || len(res.Content) != 2 {
				return "no meter"
			}
			if line, ok := res.Content[1].(*mcp.TextContent); ok && strings.Contains(line.Text, want) {
				return line.Text
			}
		}
		return "stale meter"
	}
	before := meter(" left")
	fmt.Fprint(w, `data: {"type":"token_usage","usage":{"context_length":18234,"context_limit":200000,"cost":0.0412,"last_message":{"input_tokens":4000,"cached_input_tokens":36000,"cached_write_tokens":1000,"output_tokens":500}}}`+"\n\n")
	w.(http.Flusher).Flush()
	return before + "\n" + meter("model call")
}
