package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the actual Docker Agent binary, Manager's private stdio MCP
// server and a two-call exchange using a loopback-only protocol fixture.
// Then repeat on the same live Agent with two separate MCP clients.
// Verifies: F1.9, S1.9.1, F1.12, F2.8, S1.3.2, S1.20.3.
func TestDockerAgentBinary(t *testing.T) {
	binary := os.Getenv("MANAGER_TEST_AGENT")
	if binary == "" {
		t.Skip("set MANAGER_TEST_AGENT to the standalone Docker Agent binary")
	}
	if !filepath.IsAbs(binary) || strings.ContainsAny(binary, "'\n") {
		t.Fatal("expected an absolute binary path")
	}
	var calls atomic.Int32
	holding := make(chan struct{}, 2)
	canceled := make(chan struct{}, 2)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct{ Role, Content string }
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			len(req.Tools) != 1 || req.Tools[0].Function.Name != "list" {
			t.Errorf("unexpected model request or tool set, %s", r.URL.Path)
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		if n := len(req.Messages); n > 0 && strings.Contains(req.Messages[n-1].Content, "hold-turn") {
			holding <- struct{}{}
			select {
			case <-r.Context().Done():
				canceled <- struct{}{}
			case <-time.After(12 * time.Second):
				t.Error("Docker Agent failed to cancel provider request")
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch calls.Add(1) {
		case 1:
			fmt.Fprintln(w, `data: {"id":"chatcmpl-a","model":"gpt-4o","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"list","arguments":"{}"}}]},"finish_reason":null}]}`)
			fmt.Fprintln(w)
			fmt.Fprintln(w, `data: {"id":"chatcmpl-a","model":"gpt-4o","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
		case 2:
			if n := len(req.Messages); n == 0 || req.Messages[n-1].Role != "tool" {
				t.Error("engine failed to deliver the Manager tool result")
			}
			fmt.Fprintln(w, `data: {"id":"chatcmpl-b","model":"gpt-4o","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
		default:
			t.Error("unexpected retry")
			return
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, `data: {"object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":2,"total_tokens":14}}`)
		fmt.Fprintln(w)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer api.Close()

	s := newSandbox(t)
	dir := t.TempDir()
	exe := script(t, dir, "engine", fmt.Sprintf(`export OPENAI_BASE_URL='%s/v1'
exec '%s' "$@"`, api.URL, binary))
	write(t, filepath.Join(dir, "agent.env"), "OPENAI_API_KEY=unused-for-test\n")
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-4o\npermissions: [mcp.call]\nmcp: {manager: [list]}\n")
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Answer the question., permissions: [mcp.call]}}
assignments: {app: [chat]}
networks: {team: {services: [manager]}}
actors:
  chat: {identity: app, role: chat, connection: work, agentfile: Agentfile, networks: [team], limits: {concurrency: 3}}
`)
	s.run("compose", "apply")
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 1
connections:
  work: {actor: chat, identity: app, role: chat, driver: docker-agent, model: openai/gpt-4o, executable: %q, config_dir: %q, networks: [team], mcp: {manager: [list]}, engines: {codex: {model: openai/gpt-4o, share_runner_access: true}}}
`, exe, dir))
	got := s.task("chat", `{"version":1,"request_id":"offline","input":{"prompt":"List teammates."}}`, true)
	if string(got.Result) != `"done"` || calls.Load() != 2 || got.BackendID == "" {
		t.Fatal(got, calls.Load())
	}
	contains(t, s.run("stats", "chat"), "manager.list=1", "28 tokens")
	calls.Store(0)
	s.run("up", "chat")
	defer s.run("down")
	agent := s.registry().Live("chat")
	if agent == nil || !agent.Resident() || calls.Load() != 0 {
		t.Fatal("expected an idle Agent")
	}
	for _, id := range []string{"first", "second"} {
		calls.Store(0)
		response := s.task("chat", fmt.Sprintf(`{"version":1,"request_id":"%s","engine":"codex","input":{"prompt":"List teammates."}}`, id), true)
		if response.Engine != "codex" || response.Model != "openai/gpt-4o" {
			t.Fatal("wrong model selection", response)
		}
		if string(response.Result) != `"done"` || response.BackendID == "" || response.BackendID == got.BackendID || calls.Load() != 2 || s.registry().Live("chat").ID != agent.ID {
			t.Fatal("expected separate sessions on the same Agent", response, calls.Load())
		}
		got = response
	}
	// Hold two provider calls open while the third session completes a
	// tool exchange. Cancel one explicitly and lose the other caller.
	var held []string
	var wait []func() error
	for _, id := range []string{"hold-turn-1", "hold-turn-2"} {
		cmd := s.command(t.Context(), "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(residentRequest(id))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-holding:
		case <-time.After(5 * time.Second):
			t.Fatal("missing parallel turn")
		}
		held = append(held, s.registry().Live("chat").ID)
		if len(held) == 1 {
			wait = append(wait, cmd.Wait)
		} else {
			wait = append(wait, func() error {
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				return cmd.Wait()
			})
		}
	}
	calls.Store(0)
	s.task("chat", residentRequest("third"), true)
	contains(t, s.run("ps"), "2/3", held[0], held[1])
	contains(t, s.run("stop", held[0]), "stopped")
	for _, finish := range wait {
		if finish() == nil {
			t.Fatal("canceled turn succeeded")
		}
		select {
		case <-canceled:
		case <-time.After(5 * time.Second):
			t.Fatal("missing provider cancellation")
		}
	}
	contains(t, s.run("ps"), "0/3", agent.ID)
	s.checkPrivate()
}
