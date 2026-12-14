package tests

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 1
connections:
  work: {actor: runner, identity: app, role: builder, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q, networks: [team], mcp: {manager: [list]}}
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
