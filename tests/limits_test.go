package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Verifies: F1.14.
func TestUnlimitedDuration(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	path := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, "limits: {duration: unlimited}\n"+string(base))
	s.run("compose", "apply")
	contains(t, s.run("inspect", "chat"), "unlimited")
	s.task("chat", `{"version":1,"request_id":"long","input":{"prompt":"hello"}}`, true)
}

// Invalid policies fail before registration. A spent budget preserves
// request deduplication and refuses both ordinary and interactive turns.
// Verifies: F1.14.
func TestBudgetAdmission(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	path := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	set := func(value string) {
		write(t, path, "limits: "+value+"\n"+string(base))
	}
	for _, value := range []string{"{tokens: 0}", "{tokens: -1}", "{duration: 1}", "{duration: -1m}", "{cost: .nan}", "{concurrency: 0}", "{other: 1}"} {
		set(value)
		if s.command(t.Context(), "compose", "apply").Run() == nil {
			t.Fatal("accepted", value)
		}
	}
	// Any positive duration can be set, also past the old 10m ceiling.
	set("{tokens: 65, duration: 2h, concurrency: 3}")
	contains(t, s.run("plan"), "limits", "tokens", "duration", "concurrency")
	if s.registry().Limits != nil {
		t.Fatal("plan changed the registry")
	}
	s.run("compose", "apply")
	if s.registry().Timeout("chat") != 2*time.Hour {
		t.Fatal("wrong team duration")
	}
	const first = `{"version":1,"request_id":"budget","input":{"prompt":"hello"}}`
	const next = `{"version":1,"request_id":"limit","input":{"prompt":"hello"}}`
	s.task("chat", first, true)
	contains(t, s.run("stats", "--by", "request", "--since", "today"), "REQUEST", "65", "budget")
	if res := s.task("chat", first, false); res.Error != "duplicate_request" {
		t.Fatal(res)
	}
	if res := s.task("chat", next, false); res.Error != "token_limit" || res.ProcessID != "" {
		t.Fatal(res)
	}
	contains(t, s.input("more", "session", "chat"), "token_limit")
	contains(t, s.run("ps", "--check", "--json"), `"state": "blocked"`, `"reason": "token_limit"`)
	contains(t, s.run("inspect", "chat", "--json=false"), "65 tokens/day", "3 concurrent")
	set("{cost: 5}")
	s.run("compose", "apply")
	if res := s.task("chat", next, false); res.Error != "cost_unavailable" {
		t.Fatal(res)
	}
	if len(s.registry().Processes) != 1 {
		t.Fatal("rejected tasks created Processes")
	}
	set("{}")
	s.run("compose", "apply")
	s.task("chat", next, true)
	s.checkPrivate()
}

// An active task occupies its team's slot. Another Actor must be refused
// before attempting to open a missing connection. An Actor deadline may
// shorten both the team deadline and the Agentfile timeout.
// Verifies: F1.14.
func TestTeamSlots(t *testing.T) {
	s := newSandbox(t)
	dir, config, host := engineSetup(t, s, 30)
	write(t, config, host)
	write(t, filepath.Join(dir, "ready"), "")
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
limits: {duration: 5s, concurrency: 1}
identities: {app: {}}
roles: {chat: {brief: Registered instructions.}}
assignments: {app: [chat]}
actors:
  chat: {identity: app, role: chat, connection: approved, agentfile: Agentfile, limits: {duration: 1s}}
  other: {identity: app, role: chat, connection: missing, agentfile: Agentfile}
`)
	s.run("compose", "apply")
	cmd := s.command(t.Context(), "run", "chat", "--json")
	cmd.Stdin = strings.NewReader(chatRequest("slow", "wait"))
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(4 * time.Second)
	for s.registry().Live("chat") == nil {
		if time.Now().After(end) {
			t.Fatal("slow task never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	contains(t, s.run("ps", "--check", "--json"), "actor_busy", "concurrency_limit")
	if res := s.task("other", chatRequest("second", "valid"), false); res.Error != "concurrency_limit" {
		t.Fatal(res)
	}
	if err := cmd.Wait(); err == nil || !strings.Contains(out.String(), "timeout") || time.Now().After(end) {
		t.Fatal(out.String(), err)
	}
	if res := s.task("other", chatRequest("second", "valid"), false); res.Error != "connection_denied" {
		t.Fatal(res)
	}
}
