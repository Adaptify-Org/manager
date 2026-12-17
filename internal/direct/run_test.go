package direct

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"manager/internal/harness"
)

func fixtureRepo(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	path := filepath.Join(source, "note")
	if err := os.WriteFile(path, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--template=", "-b", "main"}, {"add", "note"}, {"-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "test"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
	}
	return source
}

// Verifies: S2.7.6.
func TestPrivateDevelopment(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	source := fixtureRepo(t)
	path := filepath.Join(source, "note")
	t.Setenv("MANAGER_API_KEY", "not-for-the-shell")
	h := harness.Harness{Model: func(_ context.Context, r harness.Request) (harness.Decision, error) {
		if len(r.Tools) != 1 || r.Tools[0] != "shell" || len(r.Signals) == 0 {
			t.Fatal("wrong workspace capability")
		}
		if len(r.Results) == 0 {
			return harness.Decision{Call: &harness.Call{Name: "shell", Input: `test -z "$MANAGER_API_KEY" && echo after >note && cat note`}}, nil
		}
		if r.Results[0].Output != "exit=0\nafter\n" {
			t.Fatal(r.Results)
		}
		return harness.Decision{Answer: "done"}, nil
	}}
	patch := filepath.Join(t.TempDir(), "change.patch")
	if err := (&conversation{Harness: &h}).develop(t.Context(), source, "main", patch, strings.NewReader("edit\n/quit\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(patch); err != nil || !strings.Contains(string(data), "-before\n+after\n") {
		t.Fatal(string(data), err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "before\n" {
		t.Fatal("modified original source", err)
	}
	if err := (&conversation{Harness: &h}).develop(t.Context(), source, "main", patch, strings.NewReader(""), io.Discard); !os.IsExist(err) {
		t.Fatal("must not overwrite patches", err)
	}
}

// Verifies: S2.7.6.
func TestLocalContextCommands(t *testing.T) {
	calls := 0
	h := harness.Harness{Context: harness.Context{{Prompt: "old", Answer: "done", Results: []harness.Result{{Call: harness.Call{Name: "shell", Input: "cat label"}, Output: "secret marker " + strings.Repeat("a", 70)}}}, {Prompt: "recent", Answer: "kept"}}, Boundaries: harness.Boundaries{AllowCompact: true, MaxToolCalls: 1}, Model: func(_ context.Context, r harness.Request) (harness.Decision, error) {
		calls++
		if calls == 1 {
			return harness.Decision{Call: &harness.Call{Name: harness.CompactTool, Input: "1 short"}}, nil
		}
		return harness.Decision{Answer: "done"}, nil
	}}
	var out strings.Builder
	if err := (&conversation{Harness: &h}).chat(t.Context(), strings.NewReader("fold\n/context\n/quit\n"), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret marker") || !strings.Contains(out.String(), "Earlier assistant note: short") {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := (&conversation{Harness: &h}).chat(t.Context(), strings.NewReader("/context full\n/context restore\n/context\n"), &out); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || strings.Count(out.String(), "secret marker") != 2 || strings.Count(out.String(), "shell: cat label") != 2 || len(h.View().Context) != 3 {
		t.Fatal(calls, out.String())
	}
}

// Verifies: S2.7.6.
func TestGatewayChoice(t *testing.T) {
	for _, k := range []string{"MANAGER_MODEL", "MANAGER_BASE_URL", "MANAGER_API_KEY"} {
		t.Setenv(k, "")
	}
	const local = "http://127.0.0.1:8317/v1"
	t.Setenv("KB_OPENAI_BASE_URL", local)
	t.Setenv("KB_API_KEY_OPENAI", "fixture-key")
	var out strings.Builder
	if b, k, m, c := (&preferences{}).connection(strings.NewReader("test-model\n"), &out, true, ""); c || b != local || k != "fixture-key" || m != "test-model" || !strings.Contains(out.String(), local) || strings.Contains(out.String(), k) {
		t.Fatal("wrong gateway choice or exposed key")
	}
	if _, k, _, c := (&preferences{}).connection(strings.NewReader("/quit\n"), io.Discard, true, ""); !c || k != "" {
		t.Fatal("ignored cancellation")
	}
	check := func(tty bool) {
		t.Helper()
		out.Reset()
		if _, k, _, _ := (&preferences{}).connection(strings.NewReader("test-model\n"), &out, tty, ""); k != "" || out.Len() != 0 {
			t.Fatal("unexpected gateway fallback")
		}
	}
	check(false)
	for _, base := range []string{"https://remote.example/v1", "http://localhost.example.com/v1", local + "?key=value", "http://key@127.0.0.1/v1"} {
		t.Setenv("KB_OPENAI_BASE_URL", base)
		check(true)
	}
	t.Setenv("KB_OPENAI_BASE_URL", local)
	t.Setenv("MANAGER_MODEL", "chosen")
	check(true)
}
