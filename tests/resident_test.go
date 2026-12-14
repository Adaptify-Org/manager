package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"manager/runtime"
)

// TestResidentEndpoint is an offline protocol fixture, invoked only by
// the private executable of TestActorLifetime. TestDockerAgentBinary also
// covers the real engine and its per-session MCP working directory.
func TestResidentEndpoint(t *testing.T) {
	i := slices.Index(os.Args, "--listen")
	if i < 1 || !slices.Contains(os.Args, "--") {
		t.Skip("helper process")
	}
	if !strings.HasPrefix(os.Args[i+1], "unix://") || !slices.Contains(os.Args, ":memory:") || os.Getenv("ANTHROPIC_API_KEY") != "" {
		t.Fatal("unsafe startup")
	}
	listener, err := net.Listen("unix", strings.TrimPrefix(os.Args[i+1], "unix://"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	const id = "01234567-abcd-1234-dead-0123456789ab"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agents", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[{"name":"plain"}]`) })
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"status":"ok"}`) })
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		var data map[string]string
		if json.NewDecoder(r.Body).Decode(&data) != nil || data["title"] == "" || data["safety_policy"] != "restricted" || !runtime.ValidProcessID(filepath.Base(data["working_dir"])) {
			http.Error(w, "bad session", 400)
			return
		}
		fmt.Fprintf(w, `{"id":%q,"safety_policy":"restricted"}`, id)
	})
	mux.HandleFunc("POST /api/sessions/"+id+"/agent/plain", func(w http.ResponseWriter, r *http.Request) {
		var data struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&data) != nil || len(data.Messages) != 1 {
			http.Error(w, "bad turn", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"stream_started\",\"session_id\":%q}\n\n", id)
		if strings.Contains(data.Messages[0].Content, "hold") {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, "data: {\"type\":\"agent_choice\",\"content\":\"answer\"}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"stream_stopped\",\"session_id\":%q,\"finish_reason\":\"stop\",\"reason\":\"normal\"}\n\n", id)
	})
	mux.HandleFunc("DELETE /api/sessions/"+id, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("wait") != "true" {
			http.Error(w, "bad cleanup", 400)
			return
		}
		fmt.Fprint(w, `{"message":"session deleted"}`)
	})
	t.Fatal(http.Serve(listener, mux))
}

func lifetimeTeam(strategy string) string {
	return fmt.Sprintf(`version: 1
identities: {app: {}}
roles: {chat: {brief: Answer a question.}}
assignments: {app: [chat]}
actors:
  chat:
    identity: app
    role: chat
    connection: approved
    agentfile: Agentfile
    %s
start: [chat]
`, strategy)
}

func residentRequest(id string) string {
	return fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":%q}}`, id, id)
}

func (s sandbox) waitForActor(working bool) *runtime.Process {
	s.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		p := s.registry().Live("chat")
		if working && p != nil && p.RequestID != "" || !working && p == nil {
			return p
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.t.Fatal("timed out waiting for Actor")
	return nil
}

// Start only when selected, hold across turns, refuse busy shutdown,
// distinguish request cancellation from release, and wake after expiry.
// Verifies: S1.3.2.
func TestActorLifetime(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	contains(t, s.run("ps"), "blocked")
	dir := t.TempDir()
	test, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := script(t, dir, "docker-agent", fmt.Sprintf(`if test "$*" = version; then exit 0; fi
exec "%s" -test.run=^TestResidentEndpoint$ -- "$@"`, test))
	write(t, path, fmt.Sprintf(`version: 1
connections:
  approved: {actor: chat, identity: app, role: chat, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q}
`, exe, dir))
	team := filepath.Join(s.dir, "compose.yaml")
	for _, bad := range []string{"strategy: never", "strategy: idle", "strategy: idle\n    timeout: 0s", "strategy: idle\n    timeout: 10", "strategy: always\n    timeout: 1s", "timeout: 30m"} {
		write(t, team, lifetimeTeam(bad))
		if s.command(t.Context(), "compose", "check").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
	for i, mode := range []string{"", "strategy: on-demand", "strategy: idle\n    timeout: 400ms"} {
		write(t, team, lifetimeTeam(mode))
		s.run("compose", "apply")
		contains(t, s.run("ps", "--filter", "status=ready"), "chat", "ready", "idle")
		s.run("up")
		worker := s.registry().Live("chat")
		if worker == nil || !worker.Resident() {
			t.Fatal("expected live Agent")
		}
		contains(t, s.run("start", "chat"), worker.ID)
		contains(t, s.run("ps", "--json", "--filter", "status=online"), `"activity": "idle"`, `"active": 0`, worker.ID)
		contains(t, s.run("inspect", "chat", "--json"), `"strategy": "`+worker.Definition.Lifetime()+`"`)
		if s.command(t.Context(), "send", "chat", "no").Run() == nil {
			t.Fatal("model accepted echo command")
		}
		turn := s.task("chat", residentRequest(fmt.Sprintf("turn%d", i)), true)
		if string(turn.Result) != `"answer"` || s.registry().Live("chat").ID != worker.ID {
			t.Fatal(turn)
		}
		cmd := s.command(t.Context(), "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(residentRequest(fmt.Sprintf("hold%d", i)))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		p := s.waitForActor(true)
		if i == 2 {
			time.Sleep(500 * time.Millisecond)
		}
		contains(t, s.run("ps", "--filter", "status=working"), "online", "working", p.ID, worker.ID)
		for _, args := range [][]string{{"stop", "chat"}, {"stop", worker.ID}, {"done", "chat"}} {
			if s.command(t.Context(), args...).Run() == nil {
				t.Fatal("interrupted active request", args)
			}
		}
		s.run("stop", p.ID)
		if cmd.Wait() == nil {
			t.Fatal("stopped request succeeded")
		}
		contains(t, out.String(), "interrupted")
		contains(t, s.run("ps"), "online", "idle", worker.ID)
		switch i {
		case 0:
			if s.command(t.Context(), "done", "chat").Run() == nil {
				t.Fatal("always treated as on-demand")
			}
			s.run("stop", "chat")
		case 1:
			s.run("done", "chat")
			s.run("done", "chat")
		}
		s.waitForActor(false)
		contains(t, s.run("ps"), "ready", "idle")
		if i > 0 {
			s.task("chat", residentRequest(fmt.Sprintf("wake%d", i)), true)
			next := s.registry().Live("chat")
			if next == nil || !next.Resident() || next.ID == worker.ID {
				t.Fatal("agent did not wake")
			}
			s.run("stop", "chat")
		}
	}
	s.checkPrivate()
}
