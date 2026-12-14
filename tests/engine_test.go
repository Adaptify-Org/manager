package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const alternateCLI = `
if test "$1" = auth; then echo '{"loggedIn":true}'; exit 0; fi
while test "$1" != --session-id; do shift; done
id=$2
cat /dev/fd/4 >/dev/null
input=$(cat)
case "$input" in *hold-secret*) exec sleep 15;; esac
case "$input" in
  *secret-original*secret-response*"Current request:"*) reply=remembered;;
  *) reply=alternate;;
esac
printf '{"type":"result","subtype":"success","session_id":"%s","result":"%s"}\n' "$id" "$reply"
`

func engineHost(t *testing.T, s sandbox) func(bool) {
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
	write(t, file, strings.Replace(read(file), "limits: {concurrency: 2}", "runner_instances: true, limits: {concurrency: 3}", 1))
	s.run("compose", "apply")
	dir := t.TempDir()
	exe := script(t, dir, "claude", alternateCLI)
	path := s.run("connection", "path")
	base := read(path)
	return func(enabled bool) {
		fields := fmt.Sprintf("engines: {claude: {executable: %q, config_dir: %q, share_runner_access: %t}}, config_dir:", exe, dir, enabled)
		write(t, path, strings.Replace(base, "config_dir:", fields, 1))
	}
}

func engineTurn(id, project, engine, prompt string) string {
	return fmt.Sprintf(`{"version":1,"request_id":%q,"project":%q,"workspace_id":%q,"engine":%q,"input":{"prompt":%q}}`,
		id, project, strings.Repeat("a", 64), engine, prompt)
}

// Verifies: S1.20.3.
func TestEngineSelection(t *testing.T) {
	s := newSandbox(t)
	allow := engineHost(t, s)
	turn := engineTurn("start", "one", "claude", "hi")
	for _, raw := range []string{`null`, `""`, `"other"`, `"codex","engine":"claude"`} {
		if got := s.task("chat", strings.Replace(turn, `"claude"`, raw, 1), false); got.Error != "invalid_request" {
			t.Fatal(got)
		}
	}
	allow(false)
	if got := s.task("chat", turn, false); got.Error != "engine_unavailable" || got.ProcessID != "" {
		t.Fatal(got)
	}
	allow(true)
	var report struct {
		Engines   []string
		Capacity  int                               `json:"runner_capacity"`
		Readiness map[string]struct{ State string } `json:"engine_readiness"`
	}
	raw := s.run("inspect", "chat", "--check", "--json")
	if json.Unmarshal([]byte(raw), &report) != nil || strings.Join(report.Engines, ",") != "codex,claude" ||
		report.Readiness["claude"].State != "ready" || report.Readiness["codex"].State != "ready" ||
		report.Capacity != 3 || strings.Contains(raw, "config_dir") {
		t.Fatal(raw)
	}
	a := s.task("chat", turn, true)
	b := s.task("chat", engineTurn("next", "one", "codex", "hi"), true)
	if a.Engine != "claude" || string(a.Result) != `"alternate"` || b.Engine != "codex" || string(b.Result) != `"fresh"` ||
		a.RunnerID == "" || a.RunnerID != b.RunnerID || a.ProcessID == b.ProcessID {
		t.Fatal(a, b)
	}
	session := engineTurn("ask", "one", "codex", "secret-original") + "\n" +
		engineTurn("continue", "one", "claude", "continue") + "\n" + engineTurn("back", "one", "codex", "again")
	out := s.input(session, "session", "chat", "--json")
	contains(t, out, a.RunnerID, `"engine":"claude"`, `"result":"remembered"`, `"engine":"codex"`)
	if strings.Contains(out, "refused") || strings.Count(out, `"status":"succeeded"`) != 3 {
		t.Fatal(out)
	}
	contains(t, s.run("stats", "--details", "--json"), `"driver": "claude"`, `"driver": "codex"`)
	s.checkPrivate()
}

// Verifies: S1.20.2, S1.20.3.
func TestEngineAdmission(t *testing.T) {
	s := newSandbox(t)
	engineHost(t, s)(true)
	ids := map[string]string{}
	for project, engine := range map[string]string{"one": "codex", "two": "claude", "three": "codex"} {
		cmd := s.command(t.Context(), "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(engineTurn(project, project, engine, "hold-secret"))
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
		if p == nil || p.RequestID != project || p.Engine != engine {
			t.Fatal("wrong process")
		}
		ids[project] = p.ID
		defer s.run("stop", p.ID, "--request-id", project)
	}
	if got := s.task("chat", engineTurn("conflict", "two", "codex", "hello"), false); got.Error != "runner_busy" || got.ProcessID != "" {
		t.Fatal("engine change bypassed busy guard", got)
	}
	contains(t, s.run("ps", "-q"), ids["one"], ids["two"], ids["three"])
}
