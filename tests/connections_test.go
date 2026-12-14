package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An obsolete or ambiguous profile must never silently select an engine.
// Verifies: F1.9, S1.9.1, F1.10.
func TestEngineRequired(t *testing.T) {
	s := newSandbox(t)
	s.register("chat", "docker-agent")
	agent := filepath.Join(s.dir, "Agentfile")
	for _, bad := range []string{"codex", "claude", "docker-agent", "docker-agent\nmodel: sonnet",
		"docker-agent\nmodel: openai/../model", "docker-agent\nmodel: 'openai/{{.secret}}'",
		"docker-agent\nmodel: openai/gpt-5\nharness: codex"} {
		write(t, agent, "version: 1\ndriver: "+bad+"\n")
		if s.command(t.Context(), "compose", "apply").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
	write(t, agent, "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\n")
	compose := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"[]", "[work]", "[work, backup]", "../other", "null"} {
		write(t, compose, strings.Replace(string(base), "connection: approved", "connection: "+bad, 1))
		if s.command(t.Context(), "compose", "apply").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// Verifies: S1.9.1, F1.10.
func TestEngineBinding(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	body := chatRequest("once", "fail")
	write(t, filepath.Join(dir, "ready"), "")
	for _, bad := range []string{
		strings.Replace(host, "driver: docker-agent", "driver: claude", 1),
		strings.Replace(host, "anthropic/claude-sonnet-4-5", "openai/gpt-5", 1),
		host + "    keychain: legacy\n",
	} {
		write(t, path, bad)
		if r := s.task("chat", body, false); r.ProcessID != "" {
			t.Fatal("unapproved engine started", r)
		}
	}
	write(t, path, host)
	env := filepath.Join(dir, "agent.env")
	write(t, env, "UNUSED=fixture\n")
	if err := os.Chmod(env, 0644); err != nil {
		t.Fatal(err)
	}
	if r := s.task("chat", body, false); r.Error != "connection_unsafe" || r.ProcessID != "" {
		t.Fatal(r)
	}
	if err := os.Chmod(env, 0600); err != nil {
		t.Fatal(err)
	}
	if r := s.task("chat", body, false); r.Error != "driver_failed" || r.ProcessID == "" {
		t.Fatal(r)
	}
	if hits, err := os.ReadFile(filepath.Join(dir, "hits")); err != nil || string(hits) != "hit\n" {
		t.Fatal("retried a failed engine call")
	}
	s.checkPrivate()
}
