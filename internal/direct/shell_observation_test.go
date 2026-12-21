package direct

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gohand "github.com/SARTHAK2511/GoHand"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"manager/internal/harness"
)

// Only the marker appended by the runner is replaced. Preserve every byte of
// command output and anything WithProjection added after the original result.
func TestShellObservationMarker(t *testing.T) {
	output := "exit=0\nhello" + waitDelayMarker
	warning := "\n[harness] unsafe transcript edit rejected"
	o := shellObservation{wait: time.Second, marker: len(output)}
	got := o.render(output+waitDelayMarker+warning, gohand.Invocation{})
	if !strings.HasPrefix(got, output+warning+"\n[Manager: shell exited;") {
		t.Fatal(got)
	}
}

// Verifies: S2.7.6.
func TestShellObservations(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	cases := []struct{ name, script, field, raw, extra string }{
		{"term", `printf start; kill -TERM $$`, "", "exit=-1\nstart", "shell terminated by signal 15 (terminated)"},
		{"kill", `kill -KILL $$`, "", "exit=-1\n", "shell terminated by signal 9 (killed)"},
		{"numeric", `exit 137`, "", "exit=137\n", ""},
		{"child", `sh -c 'exit 1' | cat; printf ok`, "", "exit=0\nok", ""},
		{"spoof", `printf 'exit=-1\nOOM\n[output truncated]' >&2`, "", "exit=0\nexit=-1\nOOM\n[output truncated]", ""},
		{"pipe", `sleep 2 & printf end`, "", "exit=0\nend\n[output truncated]", "shell exited; I/O still open after 1s. Holder unknown; output may be incomplete"},
		{"over", `printf before; sleep 4`, `"timeout_s":600,`, "timeout=2s\nbefore", "timeout_s=600 exceeds the 2s host limit"},
		{"alias", `sleep 4`, `"timeout":900,`, "timeout=2s\n", "unrecognized timeout field; the field is timeout_s"},
		{"request", `printf first; sleep 4`, `"timeout_s":1,`, "command timed out\nfirst", "requested timeout_s=1 elapsed"},
		{"quiet", `printf done`, `"timeout":3,`, "exit=0\ndone", ""},
		{"redirect", `printf hi > r; cat r; rm r; exit 7`, "", "exit=7\nhi", ""},
		{"host", `sleep 4`, "", "timeout=2s\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.raw
			if tc.extra != "" {
				if tc.name == "pipe" {
					want = strings.TrimSuffix(want, "\n[output truncated]")
				}
				want += "\n[Manager: " + tc.extra + "]"
			}
			c, n := testEngine(t, func(i int, body string) string {
				if i == 1 {
					return strings.Replace(batch(tc.script), `\"command\":`, strings.ReplaceAll(tc.field, `"`, `\"`)+`\"command\":`, 1)
				}
				var req struct{ Messages []json.RawMessage }
				if err := json.Unmarshal([]byte(body), &req); err != nil {
					t.Error(err)
				}
				found := 0
				for _, r := range req.Messages {
					var m struct{ Role, Content string }
					if json.Unmarshal(r, &m) == nil && m.Role == "tool" {
						found++
						if !strings.Contains(m.Content, want) || strings.Count(m.Content, "[Manager:") != strings.Count(want, "[Manager:") || strings.Count(m.Content, waitDelayMarker) != strings.Count(want, waitDelayMarker) {
							t.Errorf("got %q; want %q", m.Content, want)
						}
					}
				}
				if found != 1 {
					t.Errorf("tool results: %d", found)
				}
				return doneReply
			})
			c.launch.shellTimeout = 2
			c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
				return localCommandFor(ctx, cwd, "", s, c.launch.shellTimeout)
			}}
			if _, err := c.submitEngine(t.Context(), "task"); err != nil {
				t.Fatal(err)
			}
			if n.Load() != 2 || len(c.Context) != 1 || len(c.Context[0].Results) != 1 {
				t.Fatal("wrong count")
			}
			if raw := c.Context[0].Results[0].Output; raw != tc.raw {
				t.Errorf("raw %q, want %q", raw, tc.raw)
			}
		})
	}
}

func TestClaudeBashTimeoutValidation(t *testing.T) {
	var calls atomic.Int32
	b := &claudeTools{host: gohand.Host{MaxCalls: 6, Execute: func(x gohand.Invocation, _ string) (string, string, error) {
		calls.Add(1)
		if x.Command == "deny" {
			return "", "", harness.ErrDenied
		}
		if x.Command == "bad" {
			return "", "", errors.New("private-test-detail")
		}
		return "exit=0\nok", "", nil
	}}}
	srv := b.server()
	if !b.accept([]string{"mcp__manager__bash"}) {
		t.Fatal("grant")
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	generic := "Manager tool unavailable or denied"
	validation := "Bash not started: timeout_s must be 0 (default) or 1–120 seconds"
	for _, tc := range []struct {
		cmd     string
		timeout int
		want    string
	}{
		{"noop", 900, validation}, {"noop", -1, validation},
		{"deny", 10, generic}, {"bad", 10, generic}, {" ", 900, generic},
		{"ok", 120, "exit=0\nok"},
	} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "bash", Arguments: map[string]any{"command": tc.cmd, "description": "control", "timeout_s": tc.timeout}})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Content) != 1 || res.IsError != (tc.cmd != "ok") {
			t.Fatal("MCP error flag")
		}
		got := res.Content[0].(*mcp.TextContent).Text
		if got != tc.want {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("validation changed dispatch")
	}
}
