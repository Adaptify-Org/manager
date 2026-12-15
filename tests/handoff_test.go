package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/runtime"
)

// Verifies: S1.21.1, S1.21.2, S1.7.1, F1.21, F2.15, S1.9.2, S1.19.2.
// Two distinct runners exercise the real CLI, provider adapter, MCP server
// and private shells. No real Docker or provider account is used. The
// application names its project and reaches the handoff through run and api,
// once through Docker Agent and once through a claude account's Claude CLI.
func TestReviewHandoff(t *testing.T) {
	for _, account := range []string{"docker-agent", "claude"} {
		t.Run(account, func(t *testing.T) { reviewHandoff(t, account) })
	}
}

func reviewHandoff(t *testing.T, account string) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	s := newSandbox(t)
	parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
	if err != nil {
		t.Fatal(err)
	}
	s.home = filepath.Join(parent, "state")
	s.project = "cortexos"
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	git("init", "-b", "feature/example")
	commit := func() {
		git("-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example")
	}
	commit()
	provider, login := filepath.Join(root, "fixture"), realDir(t)
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sock := s.exe + ".sock"
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s.dir = filepath.Join(root, "team")
	if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "compose.yaml")
	team, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, string(team)+"    runner_instances: true\n")
	model, agentfile := "openai/gpt-5", filepath.Join(s.dir, "Agentfile")
	if account == "claude" {
		model = "anthropic/claude-sonnet-4-5"
		write(t, agentfile, "version: 1\ndriver: docker-agent\nmodel: "+model+"\ntimeout_seconds: 90\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	}
	s.run("compose", "apply")
	path := s.run("connection", "path")
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main:
    driver: %s
    executable: %q
    config_dir: %q
connections:
  builder:
    actor: builder
    identity: team
    role: builder
    providers: [{name: codex, account: main, model: %s}]
    networks: [local]
    mcp: {manager: [shell]}
    shell: {persist: true, executable: /usr/bin/false, socket: %q, image: "sha256:%s"}
    terminals: {scratch: {workspace_id: %q}}
    development:
      app: {root: %q, branch: feature/example}
      other: {root: %q, branch: feature/example}
`, account, provider, login, model, sock, strings.Repeat("a", 64), strings.Repeat("c", 64), root, root))
	// The Claude CLI's session is new on each run.
	backend := func(id string) bool { return id == backendID || account == "claude" && len(id) == 36 }
	for _, check := range [][]string{{"--json"}, {"--check", "--json"}} {
		var report struct {
			Project     string
			Actor       struct{ Role string }
			Activity    struct{ Role string }
			Engines     []string
			Terminals   map[string]struct{ Live, Network bool }
			Workspace   string   `json:"shell_workspace"`
			Development []string `json:"development_projects"`
			Handoff     bool     `json:"supports_review_handoff"`
		}
		raw := s.run(append([]string{"inspect", "builder"}, check...)...)
		if json.Unmarshal([]byte(raw), &report) != nil || report.Project != "cortexos" || report.Actor.Role != "builder" || report.Activity.Role != "builder" ||
			strings.Join(report.Engines, ",") != "codex" || len(report.Terminals) != 1 || report.Terminals["scratch"].Live ||
			report.Workspace != "persistent" || strings.Join(report.Development, ",") != "app,other" || !report.Handoff ||
			strings.Contains(raw, root) {
			t.Fatal(raw)
		}
	}
	// A terminal admits only its own runner, before any engine starts, even
	// to check its version or login.
	started := func() string {
		data, _ := os.ReadFile(filepath.Join(login, "started"))
		return string(data)
	}
	before := started()
	elsewhere := fmt.Sprintf(`{"version":1,"request_id":"elsewhere","project":"scratch","workspace_id":%q,"input":{"prompt":"run scratch check"}}`, strings.Repeat("d", 64))
	if got := s.task("builder", elsewhere, false); got.Error != "terminal_unavailable" || got.ProcessID != "" || started() != before {
		t.Fatal(got, started())
	}
	red, blue := strings.Repeat("a", 64), strings.Repeat("b", 64)
	capture := fmt.Sprintf(`{"version":1,"request_id":"build","project":"app","workspace_id":%q,"capture_changes":true,"input":{"prompt":"handoff fixture"}}`, red)
	first := s.task("builder", capture, true)
	if len(first.ChangeID) != 64 || !backend(first.BackendID) || first.Engine != "codex" {
		t.Fatalf("capture: %+v", first)
	}
	commit() // The upstream branch can move without changing the review.
	check := fmt.Sprintf(`{"version":1,"request_id":"review","project":"app","workspace_id":%q,"review":{"process_id":%q,"workspace_id":%q,"change_id":%q},"input":{"prompt":"git diff --cached handoff fixture"}}`, blue, first.ProcessID, red, first.ChangeID)
	if got := s.task("builder", check, true); got.ChangeID != first.ChangeID || string(got.Result) != `"isolated"` {
		t.Fatal(got)
	}
	verify := strings.Replace(check, `"review","project"`, `"checked","verify_changes":true,"project"`, 1)
	got := s.task("builder", verify, true)
	if len(got.Candidate) != 40 || got.Checks != "passed" || got.ChangeID != first.ChangeID {
		t.Fatal(got)
	}
	bundle := filepath.Join(filepath.Dir(path), "workspaces", got.Candidate+".bundle")
	git("bundle", "verify", bundle)
	git("fetch", bundle, "refs/heads/candidate")
	git("cat-file", "-e", got.Candidate+":untracked")
	git("diff", "--exit-code", "HEAD")
	// And through the MCP control API, with lifecycle progress.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	progress := make(chan string, 16)
	client := mcp.NewClient(&mcp.Implementation{Name: "application", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			select {
			case progress <- req.Params.Message:
			default: // A burst must never stall the client.
			}
		},
	})
	api, err := client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, "api", "builder"), TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	submit := func(body, token string) (reply runtime.TaskResponse) {
		t.Helper()
		params := &mcp.CallToolParams{Name: "run", Arguments: json.RawMessage(body)}
		if token != "" {
			params.SetProgressToken(token)
		}
		res, err := api.CallTool(ctx, params)
		if err != nil || res.IsError {
			t.Fatal(res, err)
		}
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	reply := submit(strings.Replace(verify, `"checked"`, `"api-checked"`, 1), "application")
	type lifecycle struct {
		Actor, Process, Event string
		RequestID             string `json:"request_id"`
		RunnerID              string `json:"runner_id"`
	}
	var start lifecycle
	for start.Event != "start" { // Notifications may be handled out of order.
		select {
		case message := <-progress:
			start = lifecycle{}
			if err := json.Unmarshal([]byte(message), &start); err != nil {
				t.Fatal(message, err)
			}
		case <-ctx.Done():
			t.Fatal("no start progress", reply)
		}
	}
	if start.Actor != "builder" ||
		start.Process != reply.ProcessID || start.RequestID != "api-checked" || start.RunnerID == "" || start.RunnerID != reply.RunnerID ||
		reply.Status != "succeeded" || string(reply.Result) != `"isolated"` || reply.Error != "" || reply.ChangeID != first.ChangeID ||
		len(reply.Candidate) != 40 || reply.Checks != "passed" || !backend(reply.BackendID) || reply.Engine != "codex" {
		t.Fatal(start, reply)
	}
	bad := strings.Replace(capture, `"build"`, `"invalid","verify_changes":true`, 1)
	if result := s.task("builder", bad, false); result.ProcessID != "" || result.Candidate != "" {
		t.Fatal(result)
	}
	if got := s.task("builder", strings.ReplaceAll(strings.Replace(check, `"review","project"`, `"skipped","project"`, 1), "git diff --cached", "skip"), false); got.Error != "review_incomplete" {
		t.Fatal(got)
	}
	for i, bad := range []string{
		strings.Replace(check, red, blue, 1), strings.Replace(check, blue, red, 1),
		strings.Replace(check, first.ChangeID, red, 1), strings.Replace(check, `"app"`, `"other"`, 1),
	} {
		got := s.task("builder", strings.Replace(bad, `"review","project"`, fmt.Sprintf(`"bad-%d","project"`, i), 1), false)
		if got.Error != "handoff_unavailable" || got.ProcessID != "" {
			t.Fatal(got)
		}
	}
	// An unknown previous change is refused before admission. The refusal is
	// no turn of the runner, so the source change stays reviewable.
	processes := len(s.registry().Processes)
	wrong := strings.Replace(capture, `"build"`, `"mismatch","previous_change":"`+red+`"`, 1)
	if result := s.task("builder", wrong, false); result.Error != "handoff_unavailable" || result.Status != "refused" || result.ProcessID != "" {
		t.Error("run admitted a wrong previous change", result)
	}
	if got := submit(strings.Replace(wrong, "mismatch", "api-mismatch", 1), ""); got.Error != "handoff_unavailable" || got.Status != "refused" || got.ProcessID != "" {
		t.Error("api admitted a wrong previous change", got)
	}
	if n := len(s.registry().Processes); n != processes {
		t.Error("refused captures reserved", n-processes, "Processes")
	}
	if got := s.task("builder", strings.Replace(check, `"review","project"`, `"reviewable","project"`, 1), true); got.ChangeID != first.ChangeID {
		t.Fatal(got)
	}
	later := strings.Replace(capture, `"build"`, `"later","previous_change":"`+first.ChangeID+`"`, 1)
	s.task("builder", strings.Replace(later, "handoff fixture", "skip handoff fixture", 1), true)
	if got := s.task("builder", strings.Replace(check, `"review","project"`, `"stale","project"`, 1), false); got.Error != "handoff_unavailable" {
		t.Fatal(got)
	}
	if files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*-review-*")); err != nil || len(files) > 0 {
		t.Fatal("review files retained", files, err)
	}
	if strings.Contains(s.run("list"), "private-shell-result") {
		t.Fatal("source in registry")
	}
}
