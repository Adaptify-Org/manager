package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// accountHost is the control host with a choice of accounts beside its
// default openai account main: spare on the anthropic provider and backup,
// a second openai account after main, all on the same stand-in and login
// folder. It lists main alone until told otherwise.
func accountHost(t *testing.T, s sandbox) func(accounts string) {
	t.Helper()
	controlHost(t, s)
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	file := filepath.Join(s.dir, "compose.yaml")
	write(t, file, strings.Replace(read(file), "limits: {concurrency: 2}", "instances: true, limits: {concurrency: 3}", 1))
	s.run("compose", "apply")
	path := s.run("connection", "path")
	base := read(path)
	_, rest, _ := strings.Cut(base, "  main: {provider: openai, ")
	main, _, _ := strings.Cut(rest, "\n")
	base = strings.Replace(base, "connections:\n", "  spare: {provider: anthropic, "+main+"\n  backup: {provider: openai, "+main+"\nconnections:\n", 1)
	set := func(accounts string) {
		write(t, path, strings.Replace(base, "accounts: [main]", "accounts: "+accounts, 1))
	}
	set("[main]")
	return set
}

// modelTurn asks for a model, or the Actor's own for none, on project's
// instance.
func modelTurn(id, project, model, prompt string) string {
	selected := ""
	if model != "" {
		selected = fmt.Sprintf(`"model":%q,`, model)
	}
	return fmt.Sprintf(`{"version":1,"request_id":%q,"project":%q,"workspace_id":%q,%s"input":{"prompt":%q}}`,
		id, project, strings.Repeat("a", 64), selected, prompt)
}

// onAccount names the account in a request of modelTurn.
func onAccount(turn, account string) string {
	return strings.Replace(turn, `"input":`, fmt.Sprintf(`"account":%q,"input":`, account), 1)
}

// AC-0017 keeps a stable instance while a new Process uses another model. A
// model runs on the first account of its provider in the operator's order,
// or on the one the request names, and the old engine field is refused.
// Verifies: F1.13, S1.20.2, S1.20.3, F1.10.
func TestEngineSelection(t *testing.T) {
	s := newSandbox(t)
	set := accountHost(t, s)
	turn := modelTurn("start", "one", "anthropic/claude-test", "hi")
	for _, bad := range []string{
		strings.Replace(turn, `"anthropic/claude-test"`, "null", 1),
		strings.Replace(turn, `"anthropic/claude-test"`, `""`, 1),
		strings.Replace(turn, `"anthropic/claude-test"`, `"claude"`, 1),
		strings.Replace(turn, `"anthropic/claude-test"`, `"openai/gpt-5","model":"anthropic/claude-test"`, 1),
		onAccount(turn, "Spare"), onAccount(turn, ""),
		strings.Replace(turn, `"model":"anthropic/claude-test"`, `"engine":"claude"`, 1),
	} {
		if got := s.task("chat", bad, false); got.Error != "invalid_request" {
			t.Fatal(bad, got)
		}
	}
	// No approved account serves the model's provider.
	if got := s.task("chat", turn, false); got.Error != "model_unavailable" || got.ProcessID != "" || got.Cause == nil || got.Cause.Reason != "no_account" {
		t.Fatal(got, got.Cause)
	}
	set("[main, spare, backup]")
	var report struct {
		Accounts []struct {
			Name, Provider string
			Default        bool
			Readiness      struct{ State string }
		}
		Capacity int `json:"instance_capacity"`
	}
	raw := s.run("inspect", "chat", "--check", "--json")
	if json.Unmarshal([]byte(raw), &report) != nil || len(report.Accounts) != 3 || report.Accounts[0].Name != "main" || !report.Accounts[0].Default ||
		report.Accounts[1].Name != "spare" || report.Accounts[1].Provider != "anthropic" || report.Accounts[1].Default ||
		report.Accounts[0].Readiness.State != "ready" || report.Accounts[1].Readiness.State != "ready" ||
		report.Capacity != 3 || strings.Contains(raw, "config_dir") || strings.Contains(raw, "engine") {
		t.Fatal(raw)
	}
	a := s.task("chat", turn, true)
	b := s.task("chat", modelTurn("next", "one", "openai/gpt-5", "hi"), true)
	if c := s.task("chat", modelTurn("default", "one", "", "hi"), true); c.Account != b.Account || c.Model != b.Model || c.InstanceID != b.InstanceID {
		t.Fatal("omitting the model lost the Actor's own", c)
	}
	if a.Account != "spare" || a.Model != "anthropic/claude-test" || b.Account != "main" || b.Model != "openai/gpt-5" ||
		a.InstanceID == "" || a.InstanceID != b.InstanceID || a.ProcessID == b.ProcessID {
		t.Fatal(a, b)
	}
	// Two accounts of one provider: the operator's order picks, unless the
	// request names one. A named account must serve the model's provider.
	if got := s.task("chat", onAccount(modelTurn("backup", "one", "openai/gpt-5-mini", "hi"), "backup"), true); got.Account != "backup" || got.Model != "openai/gpt-5-mini" {
		t.Fatal(got)
	}
	if got := s.task("chat", modelTurn("first", "one", "openai/gpt-5-mini", "hi"), true); got.Account != "main" {
		t.Fatal(got)
	}
	for _, account := range []string{"spare", "missing"} {
		if got := s.task("chat", onAccount(modelTurn("cross", "one", "openai/gpt-5", "hi"), account), false); got.Error != "model_unavailable" ||
			got.ProcessID != "" || got.Cause == nil || got.Cause.Reason != "no_account" {
			t.Fatal(account, got)
		}
	}
	// A session changes model and account between turns.
	turns := s.converse("chat", modelTurn("ask", "one", "openai/gpt-5", "secret-original"),
		modelTurn("continue", "one", "anthropic/claude-test", "continue"), onAccount(modelTurn("back", "one", "openai/gpt-5", "again"), "backup"))
	for i, account := range []string{"main", "spare", "backup"} {
		if r := turns[i]; r.Status != "succeeded" || r.Account != account || r.InstanceID != a.InstanceID || r.ProcessID == "" || r.BackendID != backendID {
			t.Fatal(r)
		}
	}
	if string(turns[1].Result) != `"remembered"` || turns[1].Text != "remembered" {
		t.Fatal(turns[1])
	}
	contains(t, s.run("stats", "--details", "--json"), `"driver": "docker-agent"`, `"account": "spare"`, `"account": "main"`, `"model": "anthropic/claude-test"`)
	contains(t, s.run("stats", "--by", "model", "--json"), "docker-agent/anthropic/claude-test", "docker-agent/openai/gpt-5")
	contains(t, s.run("stats", "--by", "account"), "spare/anthropic/claude-test", "main/openai/gpt-5", "backup/openai/gpt-5-mini")
	s.checkPrivate()
}

// Reject every malformed account list before creating a Process or
// dispatching, and an Actor whose own model no approved account serves.
// Verifies: F1.10, S1.20.3.
func TestEngineGrant(t *testing.T) {
	s := newSandbox(t)
	accountHost(t, s)("[main, spare]")
	path := s.run("connection", "path")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := modelTurn("invalid", "one", "anthropic/claude-test", "hi")
	for invalid, want := range map[string]string{
		"accounts: [main, main]":                                         "connection_invalid",
		"accounts: [main, Spare]":                                        "connection_invalid",
		"accounts: [main, spare], model: openai/gpt-5":                   "connection_invalid",
		"providers: [{name: codex, account: main, model: openai/gpt-5}]": "connection_invalid",
		"accounts: [main, other]":                                        "account_unknown",
		"accounts: [spare]":                                              "connection_denied",
	} {
		write(t, path, strings.Replace(string(base), "accounts: [main, spare]", invalid, 1))
		if got := s.task("chat", turn, false); got.Error != want || got.ProcessID != "" {
			t.Fatal("invalid grant accepted", invalid, got)
		}
	}
	for invalid, want := range map[string]string{
		"spare: {provider: Anthropic, ":   "connection_invalid",
		"spare: {provider: anthropic/x, ": "connection_invalid",
		"spare: {":                        "connection_invalid",
		"spare: {provider: anthropic, model: anthropic/claude-test, ": "connection_invalid",
	} {
		write(t, path, strings.Replace(string(base), "spare: {provider: anthropic, ", invalid, 1))
		if got := s.task("chat", turn, false); got.Error != want || got.ProcessID != "" {
			t.Fatal("invalid account accepted", invalid, got)
		}
	}
	// No account serves the Actor's own openai model.
	write(t, path, strings.Replace(string(base), "main: {provider: openai, ", "main: {provider: google, ", 1))
	if got := s.task("chat", turn, false); got.Error != "connection_denied" || got.ProcessID != "" ||
		got.Cause == nil || got.Cause.Reason != "model" {
		t.Fatal("an Actor without an account for its model accepted", got, got.Cause)
	}
	if len(s.registry().Processes) != 0 {
		t.Fatal("invalid grant created a Process")
	}
}

// Verifies: S1.20.2, S1.20.3.
func TestEngineAdmission(t *testing.T) {
	s := newSandbox(t)
	accountHost(t, s)("[main, spare]")
	ids := map[string]string{}
	for project, model := range map[string]string{"one": "openai/gpt-5", "two": "anthropic/claude-test", "three": "openai/gpt-5"} {
		cmd := s.command(t.Context(), "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(modelTurn(project, project, model, "hold-secret"))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if cmd.Wait() == nil {
				t.Error("stopped task reported success")
			}
		}()
		line, disconnect := s.watch("events", "--json", "--request-id", project)
		contains(t, line(), `"event":"start"`)
		disconnect()
		p := s.registry().Live("chat")
		if p == nil || p.RequestID != project || p.Model != model {
			t.Fatal("wrong process")
		}
		ids[project] = p.ID
		defer s.run("stop", p.ID, "--request-id", project)
	}
	if got := s.task("chat", modelTurn("conflict", "two", "openai/gpt-5", "hello"), false); got.Error != "instance_busy" || got.ProcessID != "" {
		t.Fatal("model change bypassed busy guard", got)
	}
	contains(t, s.run("ps", "-q"), ids["one"], ids["two"], ids["three"])
	for _, report := range []string{s.run("inspect", "chat", "--json"), s.run("history", "chat"), s.run("list")} {
		if strings.Contains(report, "account_binding") {
			t.Fatal("private binding in CLI output")
		}
		contains(t, report, `"account": "spare"`, `"model": "anthropic/claude-test"`)
	}
}

// Verifies: S1.13.2, S1.20.3.
func TestSharedEngineReplay(t *testing.T) {
	s := newSandbox(t)
	accountHost(t, s)("[main, spare]")
	log := "secret-original" + strings.Repeat("x", 4096)
	turns := []string{modelTurn("first", "one", "anthropic/claude-test", log), modelTurn("second", "one", "openai/gpt-5", log), modelTurn("third", "one", "anthropic/claude-test", "continue"), modelTurn("fourth", "one", "openai/gpt-5", "again")}
	initial := s.input(strings.Join(turns[:3], "\n")+"\n", "session", "chat", "--json")
	if strings.Count(initial, `"status":"succeeded"`) != 3 || s.registry().Processes[2].Usage.HistorySavedBytes != 0 {
		t.Fatal("default workflow packed history", initial)
	}
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npack_repeats: true\n")
	s.run("compose", "apply")
	for i := range turns {
		turns[i] = strings.Replace(turns[i], `"request_id":"`, `"request_id":"pack-`, 1)
	}
	out := s.input(strings.Join(turns, "\n")+"\n", "session", "chat", "--json")
	if strings.Count(out, `"status":"succeeded"`) != 4 {
		t.Fatal(out)
	}
	p := s.registry().Processes[3:]
	if len(p) != 4 || p[1].Usage.HistorySavedBytes != 0 || !p[1].Usage.Repeated {
		t.Fatal("incorrect accounting for repeat of current task")
	}
	for _, turn := range p[2:] {
		if turn.Usage.HistorySavedBytes < 3900 || turn.Usage.HistoryBytes > 4800 {
			t.Fatal(turn.Model, turn.Usage)
		}
	}
	contains(t, s.run("trace", "pack-third", "--json"), `"history_saved_bytes"`)
	s.checkPrivate()
}
