package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two model calls occupy independent slots on one Actor. Completing the
// older one first releases its own slot and leaves the other call intact.
// Verifies: F1.3, F1.7, F1.15, F2.7.
func TestConcurrentTasks(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	body := strings.Replace(chatCLI, "input=$(cat)", `input=$(cat)
case "$input" in
  *hold-first*) gate=first;;
  *hold-second*) gate=second;;
  *) gate="";;
esac
count=0
while test -n "$gate" && ! test -f "$DOCKER_AGENT_DATA_DIR/$gate"; do
  count=$((count+1))
  test "$count" -lt 500 || exit 7
  sleep 0.02
done`, 1)
	exe := script(t, dir, "docker-agent", body)
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}]}
`, exe, dir))
	file := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	set := func(n int) {
		write(t, file, strings.Replace(string(base), "agentfile: Agentfile", fmt.Sprintf("agentfile: Agentfile, limits: {concurrency: %d}", n), 1))
	}
	set(0)
	if s.command(t.Context(), "compose", "apply").Run() == nil {
		t.Fatal("allowed zero slots")
	}
	set(2)
	s.run("compose", "apply")
	request := func(id string) string {
		return fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":"hold-%s"}}`, id, id)
	}
	start := func(key string, slot int) (string, func()) {
		t.Helper()
		cmd := s.command(t.Context(), "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(request(key))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		end := time.Now().Add(4 * time.Second)
		for {
			p := s.registry().Live("chat")
			if p != nil && p.RequestID == key && p.Slot == slot {
				return p.ID, func() {
					write(t, filepath.Join(dir, key), "")
					if err := cmd.Wait(); err != nil {
						t.Fatal(err, out.String())
					}
					contains(t, out.String(), p.ID, "succeeded")
				}
			}
			if time.Now().After(end) {
				t.Fatal("missing slot", slot)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	first, releaseFirst := start("first", 0)
	second, releaseSecond := start("second", 1)
	contains(t, s.run("ps", "--filter", "driver=docker-agent"), "2/2", first, second, "1 registered", "1 online, 0 ready, 0 blocked", "1 working, 0 idle")
	contains(t, s.run("ps", "--json"), `"processes"`, first, second, `"capacity": 2`)
	contains(t, s.run("inspect", "chat"), first, second)
	contains(t, s.run("ps", "--filter", "process="+first), "2/2", first)
	if got := s.run("ps", "-q"); got != first+"\n"+second || s.run("ps", "-q", "--filter", "process="+first) != first {
		t.Fatal(got)
	}
	if res := s.task("chat", request("first"), false); res.Error != "duplicate_request" || res.ProcessID != first {
		t.Fatal(res)
	}
	if res := s.task("chat", request("third"), false); res.Error != "actor_busy" {
		t.Fatal(res)
	}
	releaseFirst()
	set(1)
	if s.command(t.Context(), "compose", "apply").Run() == nil {
		t.Fatal("discarded an occupied slot")
	}
	if got := s.run("ps", "-q"); got != second {
		t.Fatal(got)
	}
	s.task("chat", request("third"), true)
	contains(t, s.run("ps"), "1/2", second)
	releaseSecond()
	s.run("compose", "apply")
	contains(t, s.run("ps"), "1 registered", "0 online, 1 ready, 0 blocked", "0 working, 1 idle")
	if r := s.registry(); len(r.Processes) != 3 || r.Processes[2].Slot != 0 {
		t.Fatal("did not reuse the free slot")
	}
	s.checkPrivate()
}
