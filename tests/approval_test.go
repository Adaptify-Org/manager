package tests

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The provider initiates the request. The session reports the real Process
// and permission IDs, and the original model turn continues after a decision.
// Verifies: F1.16, F2.18, S1.3.1, S2.6.1.
func TestAgentApproval(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, model := range []string{"openai/gpt-5", "anthropic/claude-sonnet-4-5"} {
		t.Run(model, func(t *testing.T) {
			s := newSandbox(t)
			doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, agentfile: Runner, connection: work, networks: [team]}\n", 1)
			write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [request]}\n")
			messageSetup(s, doc)
			path := s.run("connection", "path")
			host := fmt.Sprintf(`version: 1
connections:
  work: {actor: runner, identity: app, role: builder, driver: docker-agent, model: %s, executable: %q, config_dir: %q, networks: [team], mcp: {manager: [request]}}
`, model, exe, dir)
			write(t, path, strings.Replace(host, "[request]", "[send]", 1))
			if res := s.task("runner", chatRequest("out-of-policy", "test"), false); res.Error != "connection_denied" {
				t.Fatal(res)
			}
			write(t, path, host)
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			cmd := s.command(ctx, "session", "runner", "--json")
			cmd.Stdin = strings.NewReader(`{"version":1,"request_id":"allow","input":{"prompt":"check"}}` + "\n" +
				`{"version":1,"request_id":"deny","input":{"prompt":"deny this"}}` + "\n")
			out, err := cmd.StdoutPipe()
			if err != nil || cmd.Start() != nil {
				t.Fatal("session start", err)
			}
			var events []string
			lines := bufio.NewScanner(out)
			for lines.Scan() {
				var event struct {
					Type       string
					Permission approval
					Result     string
				}
				if err := json.Unmarshal(lines.Bytes(), &event); err != nil || strings.Contains(lines.Text(), "secret") {
					t.Fatal("bad session event", err)
				}
				if event.Type == "permission" {
					q := event.Permission
					if q.Actor != "runner" || q.Target != "reviewer" || q.State != "pending" {
						t.Fatal(q)
					}
					action := "approve"
					if q.RequestID == "deny" {
						// A pending request must not outlive host authorization.
						write(t, path, strings.Replace(host, "[request]", "[send]", 1))
						if s.command(ctx, "approve", q.ID).Run() == nil {
							t.Fatal("ignored revoked request tool")
						}
						write(t, path, host)
						action = "deny"
					}
					s.run(action, q.ID, "--request-id", q.RequestID, "--json")
					events = append(events, action)
				}
				if event.Type == "result" {
					events = append(events, event.Result)
				}
			}
			if err := cmd.Wait(); err != nil || strings.Join(events, "/") != "approve/received/deny/declined" {
				t.Fatal(events, err)
			}
			contains(t, s.run("stats", "runner"), "manager.request=2")
			// A stopped turn cannot leave a usable permission behind.
			waiting := s.command(ctx, "session", "runner", "--json")
			waiting.Stdin = strings.NewReader(`{"version":1,"request_id":"waiting","input":{"prompt":"check"}}`)
			var reply strings.Builder
			waiting.Stdout = &reply
			if err := waiting.Start(); err != nil {
				t.Fatal(err)
			}
			q := pending(t, s)
			line, disconnect := s.watch("events", "--request-id", "waiting", "--json")
			contains(t, line(), q.Process, "start")
			contains(t, line(), q.ID, "permission_pending")
			disconnect()
			contains(t, s.run("stop", q.Process, "--request-id", "waiting"), "stopped")
			if err := waiting.Wait(); err != nil {
				t.Fatal(err)
			}
			contains(t, reply.String(), "stopped", "interrupted")
			if s.command(ctx, "approve", q.ID).Run() == nil {
				t.Fatal("approved a cancelled task")
			}
			contains(t, s.run("events", "--process", q.Process, "--json"), q.ID, "permission_expired", "stopped")
			s.checkPrivate()
		})
	}
}
