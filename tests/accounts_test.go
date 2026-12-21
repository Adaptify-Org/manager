package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"manager/internal/testenv"
	"manager/runtime"
)

// One Actor lists an openai account on Docker Agent and an anthropic account
// on the Claude CLI. A session moves between their models on one instance and
// carries its earlier turns, each turn starts only its own account's engine
// and login folder, and the Actor is never kept online. A signed-out account
// refuses its own models before a Process exists and names itself, the
// other still runs, and manager ps --check reads the Actor by the account
// of its own model alone.
// Verifies: F1.10, S1.20.3, F1.20, F2.14.
func TestAccountTurns(t *testing.T) {
	testenv.NeedUserName(t)
	s := newSandbox(t)
	accountHost(t, s)
	agentDir, agentExe := agentLogin(t)
	claudeDir, claudeExe := claudeLogin(t)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  cli: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main, cli]}
`, agentExe, agentDir, claudeExe, claudeDir))
	type account struct {
		Name, Provider string
		Default        bool
		Readiness      struct {
			State, Reason string
			Cause         struct{ Reason, Account string }
		}
	}
	inspect := func() map[string]account {
		t.Helper()
		var r struct{ Accounts []account }
		raw := s.run("inspect", "chat", "--check", "--json")
		if json.Unmarshal([]byte(raw), &r) != nil || len(r.Accounts) != 2 || r.Accounts[0].Name != "main" || !r.Accounts[0].Default ||
			r.Accounts[1].Name != "cli" || r.Accounts[1].Provider != "anthropic" ||
			strings.Contains(raw, agentDir) || strings.Contains(raw, claudeDir) || strings.Contains(raw, "secret") {
			t.Fatal(raw)
		}
		return map[string]account{"main": r.Accounts[0], "cli": r.Accounts[1]}
	}
	// manager ps --check reads the Actor by the account of its own model.
	actorCheck := func() string {
		t.Helper()
		var ps struct {
			Actors []struct {
				Actor     string
				Readiness struct{ State, Reason string }
			}
		}
		if err := json.Unmarshal([]byte(s.run("ps", "--check", "--json")), &ps); err != nil {
			t.Fatal(err)
		}
		for _, row := range ps.Actors {
			if row.Actor == "chat" {
				return row.Readiness.State + " " + row.Readiness.Reason
			}
		}
		return "missing"
	}
	got := inspect()
	if got["main"].Readiness.State != "ready" || got["cli"].Readiness.State != "ready" || actorCheck() != "ready " {
		t.Fatal(got)
	}
	// The engine shown covers every account, not the default alone.
	contains(t, s.run("inspect", "chat", "--json=false"), "main (openai, default)", "cli (anthropic)")
	if strings.Contains(s.run("inspect", "chat", "--json"), "model_engine") {
		t.Fatal("a mixed Actor reads as Claude CLI only")
	}

	// One session: the Docker Agent turn, then the Claude CLI turn.
	const gpt, sonnet = "openai/gpt-5", "anthropic/claude-sonnet-4-5"
	turns := s.converse("chat", modelTurn("ask", "one", gpt, "secret-original"), modelTurn("next", "one", sonnet, "plain"))
	for i, want := range [][2]string{{"main", gpt}, {"cli", sonnet}} {
		if r := turns[i]; r.Status != "succeeded" || r.Account != want[0] || r.Model != want[1] ||
			r.InstanceID == "" || r.InstanceID != turns[0].InstanceID {
			t.Fatal(i, r)
		}
	}
	if turns[1].Text != "hello" || after(claudeArgs(t, claudeDir), "--model") != "claude-sonnet-4-5" {
		t.Fatal(turns[1])
	}
	// The Claude CLI got the Docker Agent turn as earlier conversation.
	contains(t, read(t, filepath.Join(claudeDir, "input")), "Earlier turns", "secret-original", "secret-response", `Current request:\nplain`)
	// Each engine ran with its own account alone.
	ranAlone(t, agentDir, agentExe, claudeDir)
	ranAlone(t, claudeDir, claudeExe, agentDir)
	contains(t, read(t, filepath.Join(claudeDir, "environment")), "PATH="+claudeDir+":")

	// signedOut is a refusal before any Process that names the account.
	signedOut := func(id, model, account string) {
		t.Helper()
		before := len(s.registry().Processes)
		r := s.task("chat", modelTurn(id, "one", model, "plain"), false)
		if r.Error != "model_unavailable" || r.ProcessID != "" || r.Cause == nil || r.Cause.Reason != "signed_out" || r.Cause.Account != account ||
			len(s.registry().Processes) != before {
			t.Fatal(r, r.Cause)
		}
	}

	// A signed-out Claude login stops only its own models, and the Actor
	// still reads ready.
	write(t, filepath.Join(claudeDir, "signed-out"), "")
	if got := inspect(); got["cli"].Readiness.Reason != "login_required" || got["cli"].Readiness.Cause.Account != "cli" ||
		got["main"].Readiness.State != "ready" || actorCheck() != "ready " {
		t.Fatal(got)
	}
	signedOut("out", sonnet, "cli")
	if r := s.task("chat", modelTurn("on", "one", gpt, "hi"), true); r.Account != "main" || r.InstanceID != turns[0].InstanceID {
		t.Fatal(r)
	}

	// So does a Docker Agent account whose doctor finds no credential for
	// its provider, and then the Actor reads blocked. A connection check
	// names the refusal and the account.
	if err := os.Remove(filepath.Join(claudeDir, "signed-out")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(agentDir, "signed-out"), "")
	if got := inspect(); got["main"].Readiness.Reason != "login_required" || got["cli"].Readiness.State != "ready" ||
		actorCheck() != "blocked login_required" {
		t.Fatal(got)
	}
	if out, err := s.command(t.Context(), "connection", "check", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "login_required") ||
		!strings.Contains(string(out), "account=main") {
		t.Fatalf("a signed-out Docker Agent account passed the check: %s", out)
	}
	signedOut("away", gpt, "main")
	if r := s.task("chat", modelTurn("back", "one", sonnet, "plain"), true); r.Account != "cli" || r.InstanceID != turns[0].InstanceID {
		t.Fatal(r)
	}
	if err := os.Remove(filepath.Join(agentDir, "signed-out")); err != nil {
		t.Fatal(err)
	}

	// The Actor is never kept online, and no process starts for it.
	before := len(s.registry().Processes)
	if out, err := s.command(t.Context(), "up", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "several accounts runs one process per task") {
		t.Fatalf("kept a mixed Actor online: %s", out)
	}
	if processes := s.registry().Processes; len(processes) != before || slices.ContainsFunc(processes, func(p runtime.Process) bool { return p.Resident() }) {
		t.Fatal("up started a process")
	}
}

// An approval remembered on a turn of one account and model does not apply
// to a turn on the other account of the same instance.
// Verifies: S1.20.3.
func TestAccountApproval(t *testing.T) {
	testenv.NeedUserName(t)
	dir, login := t.TempDir(), realDir(t)
	exe := filepath.Join(t.TempDir(), "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	// Each account has a stand-in of its own that notes each start in its
	// own login folder.
	wrap := func(folder, name string) string {
		return script(t, folder, name, fmt.Sprintf("echo \"$0\" >>\"${DOCKER_AGENT_DATA_DIR:-}${CLAUDE_CONFIG_DIR:-}/exe\"\nexec %q \"$@\"\n", exe))
	}
	agentExe, claudeExe := wrap(dir, "docker-agent"), wrap(login, "claude")
	s := newSandbox(t)
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, instances: true, agentfile: Runner, connection: work, networks: [team]}\n", 1)
	write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [request]}\n")
	messageSetup(s, doc)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  cli: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  work: {actor: runner, identity: app, role: builder, accounts: [main, cli], networks: [team], mcp: {manager: [request]}}
`, agentExe, dir, claudeExe, login))
	ask := func(id, model, account string, remember bool) {
		t.Helper()
		cmd := s.command(t.Context(), "run", "runner", "--json")
		cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":%q,"project":"one","workspace_id":%q,"model":%q,"input":{"prompt":"check"}}`, id, strings.Repeat("a", 64), model))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if remember {
			q := pending(t, s)
			if q.RequestID != id {
				t.Fatal("permission belongs to another request")
			}
			s.run("approve", q.ID, "--always", "--confirm", q.Preview.Confirm)
		}
		if err := cmd.Wait(); err != nil || !strings.Contains(out.String(), `"account":"`+account+`"`) {
			t.Fatal(err, out.String())
		}
	}
	ask("first", "openai/gpt-5", "main", true)
	ask("other", "anthropic/claude-test", "cli", true)
	ask("again", "openai/gpt-5", "main", false)
	ask("last", "anthropic/claude-test", "cli", false)
	if len(s.registry().Permissions(false)) != 2 {
		t.Fatal("a remembered permission crossed accounts or was lost")
	}
	// Every start used its own account's stand-in, engine and login folder.
	for _, own := range [][3]string{{dir, agentExe, "run doctor"}, {login, claudeExe, "-p auth"}} {
		starts := strings.Fields(read(t, filepath.Join(own[0], "exe")))
		modes := strings.Fields(read(t, filepath.Join(own[0], "started")))
		if len(starts) < 2 || slices.ContainsFunc(starts, func(s string) bool { return s != own[1] }) ||
			slices.ContainsFunc(modes, func(m string) bool { return !slices.Contains(strings.Fields(own[2]), m) }) {
			t.Fatal(own[0], starts, modes)
		}
	}
}

// A task that names a second Docker Agent account starts that account's
// executable with its own env file and login folder, after a Docker Agent
// or a Claude CLI default, and nothing of the default's. Such an Actor is
// never kept online, and the refusal says why.
// Verifies: F1.10, S1.20.3.
func TestAccountAgentTurns(t *testing.T) {
	for _, first := range []string{"docker-agent", "claude"} {
		t.Run(first, func(t *testing.T) {
			s := newSandbox(t)
			defaultDir, defaultExe := agentLogin(t)
			model := "openai/gpt-5"
			if first == "claude" {
				defaultDir, defaultExe = claudeLogin(t)
				model = "anthropic/claude-sonnet-4-5"
			}
			dir, exe := agentLogin(t)
			write(t, s.register("chat", "docker-agent\nmodel: "+model), fmt.Sprintf(`version: 3
accounts:
  first: {provider: %s, driver: %s, executable: %q, config_dir: %q}
  second: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [first, second]}
`, providerOf(model), first, defaultExe, defaultDir, exe, dir))
			r := s.task("chat", `{"version":1,"request_id":"r1","model":"openai/gpt-5-mini","account":"second","input":{"prompt":"hi"}}`, true)
			if r.Account != "second" || r.Model != "openai/gpt-5-mini" || string(r.Result) != `"fresh"` {
				t.Fatal(r)
			}
			ranAlone(t, dir, exe, defaultDir)
			for _, name := range []string{"run", "args"} {
				if _, err := os.Stat(filepath.Join(defaultDir, name)); err == nil {
					t.Fatal("the default account's engine ran")
				}
			}
			if strings.Contains(s.run("inspect", "chat", "--json"), "model_engine") {
				t.Fatal("a mixed Actor reads as Claude CLI only")
			}
			out, err := s.command(t.Context(), "up", "chat").CombinedOutput()
			if err == nil || !strings.Contains(string(out), "several accounts runs one process per task") {
				t.Fatalf("kept a mixed Actor online: %s", out)
			}
		})
	}
}

// A wake flag left from an Agent kept online on one account never wakes one
// once the connection lists several accounts: each turn, on either engine,
// runs as its own process.
// Verifies: F1.10.
func TestAccountWake(t *testing.T) {
	testenv.NeedUserName(t)
	s := newSandbox(t)
	agentDir, agentExe := agentLogin(t)
	claudeDir, claudeExe := claudeLogin(t)
	path := s.register("chat", "docker-agent")
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  cli: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main, cli]}
`, agentExe, agentDir, claudeExe, claudeDir))
	registry := filepath.Join(filepath.Dir(path), "registry.json")
	var saved map[string]any
	if err := json.Unmarshal([]byte(read(t, registry)), &saved); err != nil {
		t.Fatal(err)
	}
	saved["wake"] = map[string]bool{"chat": true}
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	write(t, registry, string(data))
	for id, turn := range map[string]string{"cli": `"anthropic/claude-sonnet-4-5","input":{"prompt":"plain"}`, "main": `"openai/gpt-5","input":{"prompt":"hi"}`} {
		if r := s.task("chat", `{"version":1,"request_id":"`+id+`","model":`+turn+`}`, true); r.Status != "succeeded" || r.Account != id {
			t.Fatal(r)
		}
	}
	if slices.ContainsFunc(s.registry().Processes, func(p runtime.Process) bool { return p.Resident() }) {
		t.Fatal("a turn woke an Agent")
	}
}

// recordRun makes an engine stand-in note, in its own login folder, the
// executable and arguments it was started with, its environment and input.
const recordRun = `input=$(cat)
printf '%s\n' "$0" "$*" >"$FOLDER/run"
printf '%s' "$input" >"$FOLDER/input"
env >"$FOLDER/environment"`

// agentLogin is a Docker Agent account whose folder holds a private env file.
func agentLogin(t *testing.T) (dir, exe string) {
	t.Helper()
	dir = realDir(t)
	write(t, filepath.Join(dir, "agent.env"), "PROVIDER_KEY=fixture\n")
	return dir, script(t, dir, "docker-agent", strings.Replace(chatCLI, "input=$(cat)", strings.ReplaceAll(recordRun, "FOLDER", "DOCKER_AGENT_DATA_DIR"), 1))
}

// claudeLogin is a Claude CLI account. A plain request after earlier turns
// gets the plain answer.
func claudeLogin(t *testing.T) (dir, exe string) {
	t.Helper()
	dir = realDir(t)
	return dir, script(t, dir, "claude", strings.NewReplacer("input=$(cat)", strings.ReplaceAll(recordRun, "FOLDER", "CLAUDE_CONFIG_DIR"),
		`*'"prompt":"plain"'*)`, `*'"prompt":"plain"'*|*'Current request:\nplain"'*)`).Replace(claudeCLI))
}

// ranAlone checks that the last engine run in a login folder started with
// that account's executable and folder, and a Docker Agent run with its env
// file, with no path of the other accounts.
func ranAlone(t *testing.T, dir, exe string, others ...string) {
	t.Helper()
	run, env := read(t, filepath.Join(dir, "run")), read(t, filepath.Join(dir, "environment"))
	if !strings.HasPrefix(run, exe+"\n") || !strings.Contains(env, "="+dir+"\n") ||
		filepath.Base(exe) == "docker-agent" && !strings.Contains(run, " --env-from-file "+filepath.Join(dir, "agent.env")+" ") {
		t.Fatal("the engine started without its own account", run)
	}
	for _, other := range others {
		if strings.Contains(run+env, other) {
			t.Fatal("the engine saw another account", run)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
