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
	"sync/atomic"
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
	dir := os.Getenv("DOCKER_AGENT_DATA_DIR")
	if _, err := os.Stat(filepath.Join(dir, "slow")); err == nil {
		write(t, filepath.Join(dir, "launching"), "yes")
		for {
			if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	listener, err := net.Listen("unix", strings.TrimPrefix(os.Args[i+1], "unix://"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	const id = "01234567-abcd-1234-dead-0123456789ab"
	var workdir atomic.Value
	mux := http.NewServeMux()
	teams := os.Args[len(os.Args)-1]
	mux.HandleFunc("GET /api/agents", func(w http.ResponseWriter, r *http.Request) {
		files, _ := filepath.Glob(filepath.Join(teams, "*.yaml"))
		var agents []map[string]string
		for _, name := range files {
			agents = append(agents, map[string]string{"name": strings.TrimSuffix(filepath.Base(name), ".yaml")})
		}
		json.NewEncoder(w).Encode(agents)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"status":"ok"}`) })
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		var data map[string]string
		if json.NewDecoder(r.Body).Decode(&data) != nil || data["title"] == "" || data["safety_policy"] != "restricted" || !runtime.ValidProcessID(filepath.Base(data["working_dir"])) {
			http.Error(w, "bad session", 400)
			return
		}
		workdir.Store(data["working_dir"])
		fmt.Fprintf(w, `{"id":%q,"safety_policy":"restricted"}`, id)
	})
	mux.HandleFunc("POST /api/sessions/"+id+"/agent/{team}", func(w http.ResponseWriter, r *http.Request) {
		var data struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&data) != nil || len(data.Messages) != 1 {
			http.Error(w, "bad turn", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"stream_started\",\"session_id\":%q}\n\n", id)
		if strings.Contains(data.Messages[0].Content, "hold") && !strings.Contains(data.Messages[0].Content, "continue fixture") {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		answer := "answer"
		if strings.Contains(data.Messages[0].Content, "meter") {
			answer = residentMeter(r.Context(), w, teams, workdir.Load().(string))
		} else if strings.Contains(data.Messages[0].Content, "continue fixture") {
			answer = residentContinue(r.Context(), teams, r.PathValue("team"), workdir.Load().(string), data.Messages[0].Content)
			if answer == "discarded-reply-8812" {
				fmt.Fprint(w, "data: {\"type\":\"tool_call\",\"tool_call\":{\"id\":\"c\",\"function\":{\"name\":\"continue\"}}}\n\n")
				fmt.Fprint(w, "data: {\"type\":\"tool_call_response\",\"tool_call_id\":\"c\",\"result\":{}}\n\n")
			}
		}
		content, _ := json.Marshal(answer)
		fmt.Fprintf(w, "data: {\"type\":\"agent_choice\",\"content\":%s}\n\n", content)
		fmt.Fprintf(w, "data: {\"type\":\"stream_stopped\",\"session_id\":%q,\"finish_reason\":\"stop\",\"reason\":\"normal\"}\n\n", id)
	})
	mux.HandleFunc("DELETE /api/sessions/"+id, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("wait") != "true" {
			http.Error(w, "bad cleanup", 400)
			return
		}
		if _, err := os.Stat(filepath.Join(os.Getenv("DOCKER_AGENT_DATA_DIR"), "uncertain")); err == nil {
			w.WriteHeader(http.StatusAccepted)
		}
		fmt.Fprint(w, `{"message":"session deleted"}`)
	})
	t.Fatal(http.Serve(listener, mux))
}

func lifetimeTeam(strategy string) string {
	return fmt.Sprintf(`version: 1
identities: {app: {}}
roles: {chat: {brief: Answer a question., permissions: [mcp.call]}}
networks: {team: {services: [manager]}}
assignments: {app: [chat]}
actors:
  chat:
    identity: app
    role: chat
    networks: [team]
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
// AC-0007 checks the online, idle supervisor before the first task.
// Verifies: S1.3.2, F2.7, S2.7.1.
func TestActorLifetime(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	contains(t, s.run("ps"), "blocked")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [read]}\nvolumes: [/workspace]\n")
	write(t, filepath.Join(dir, "README.md"), "fixture")
	test, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := script(t, dir, "docker-agent", fmt.Sprintf(`if test "$*" = version; then exit 0; fi
exec "%s" -test.run=^TestResidentEndpoint$ -- "$@"`, test))
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}], networks: [team], mcp: {manager: [read]}, volumes: {blue: {root: %q, files: [README.md]}}}
`, exe, dir, dir))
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
		if i == 0 {
			write(t, filepath.Join(dir, "slow"), "yes")
			start := s.command(t.Context(), "up")
			if err := start.Start(); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(dir, "launching")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("Agent launch did not begin")
				}
				time.Sleep(10 * time.Millisecond)
			}
			ps := s.run("ps", "--check", "--filter", "status=starting")
			write(t, filepath.Join(dir, "release"), "yes")
			if err := start.Wait(); err != nil {
				t.Fatal(err)
			}
			contains(t, ps, "chat", "agent starting", "1 starting", "0 working, 1 idle")
		} else {
			s.run("up")
		}
		worker := s.registry().Live("chat")
		if worker == nil || !worker.Resident() {
			t.Fatal("expected live Agent")
		}
		contains(t, s.run("start", "chat"), worker.ID)
		contains(t, s.run("ps", "--json", "--filter", "status=online"), `"state": "online"`, `"activity": "idle"`, `"active": 0`, `"agent_process": "`+worker.ID+`"`)
		contains(t, s.run("inspect", "chat", "--json"), `"strategy": "`+worker.Definition.Lifetime()+`"`)
		if s.command(t.Context(), "send", "chat", "no").Run() == nil {
			t.Fatal("model accepted echo command")
		}
		if s.command(t.Context(), "mount", "chat", "blue:/workspace:ro").Run() == nil {
			t.Fatal("idle supervisor accepted a temporary task mount")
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
		s.run("mount", "chat", "blue:/workspace:ro")
		contains(t, s.run("mount", "chat"), "blue:/workspace:ro")
		s.run("unmount", "chat", "/workspace")
		if i == 2 {
			time.Sleep(500 * time.Millisecond)
		}
		contains(t, s.run("ps", "--filter", "status=working"), "STATE", "ACTIVITY", "STRATEGY", "1 online", "1 working", "task="+p.ID, "agent="+worker.ID)
		if got := s.run("ps", "-q", "--filter", "process="+worker.ID, "--filter", "status=idle"); got != "" {
			t.Fatal("filtering by supervisor hid active work", got)
		}
		contains(t, s.run("inspect", "chat", "--json=false"), "Agent process", worker.ID, "Task process", p.ID, "Task timeout")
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
			write(t, filepath.Join(dir, "agent.env"), "TEST_ONLY=changed\n")
			contains(t, s.run("ps", "--check", "--json"), "agent_restart_required")
			if s.command(t.Context(), "start", "chat").Run() == nil {
				t.Fatal("reused a stale binding")
			}
			if res := s.task("chat", residentRequest("stale"), false); res.Error != "agent_restart_required" || res.ProcessID != "" {
				t.Fatal(res)
			}
			s.run("restart", "chat")
			next := s.registry().Live("chat")
			if next == nil || next.ID == worker.ID {
				t.Fatal("expected a replacement Agent")
			}
			contains(t, s.run("inspect", "chat", "--json"), `"last_process_id": "`+next.ID+`"`, `"last_task_id": "`+p.ID+`"`, `"last_status": "stopped"`, `"runs": 2`)
			contains(t, s.run("inspect", "chat", "--json=false"), "Latest task", "stopped", "online / idle")
			s.task("chat", residentRequest("refreshed"), true)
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
	write(t, team, lifetimeTeam(""))
	s.run("up")
	write(t, filepath.Join(dir, "uncertain"), "")
	if res := s.task("chat", residentRequest("uncertain"), false); res.Error != "session_cleanup_failed" || res.Result != nil {
		t.Fatal(res)
	}
	if res := s.task("chat", residentRequest("after"), false); res.Error != "agent_unavailable" || res.ProcessID != "" {
		t.Fatal(res)
	}
	s.run("down")
	s.checkPrivate()
}
