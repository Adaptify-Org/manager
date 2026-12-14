package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Speak only the model protocol over loopback. Docker Agent discovers the
// real shell schema and submits a command, then waits for a decision.
// Verifies: S1.19.3
func testAgentMount(t *testing.T, s sandbox, config, root, id, binary string) {
	s.t = t
	if !filepath.IsAbs(binary) || strings.ContainsAny(binary, "'\n") {
		t.Fatal("expected an absolute binary path")
	}
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct {
					Name, Description string
					Parameters        json.RawMessage
				}
			}
			Messages []struct{ Role, Content string }
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) != 1 ||
			req.Tools[0].Function.Name != "shell" || !strings.Contains(req.Tools[0].Function.Description, "sdk:rw") ||
			!bytes.Contains(req.Tools[0].Function.Parameters, []byte(`"mount"`)) {
			t.Error("Docker Agent did not receive the scoped shell tool")
			http.Error(w, "unexpected", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch calls.Add(1) {
		case 1:
			fmt.Fprintln(w, `data: {"id":"chatcmpl-a","model":"gpt-4o","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"shell","arguments":"{\"mount\":\"sdk:ro\",\"command\":\"cat /mnt/sdk/version > /repo/checked-by-agent && echo compared\"}"}}]},"finish_reason":null}]}`)
			fmt.Fprintln(w)
			fmt.Fprintln(w, `data: {"id":"chatcmpl-a","model":"gpt-4o","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
		case 2:
			if n := len(req.Messages); n == 0 || req.Messages[n-1].Role != "tool" || !strings.Contains(req.Messages[n-1].Content, "compared") {
				t.Error("missing tool result")
			}
			fmt.Fprintln(w, `data: {"id":"chatcmpl-b","model":"gpt-4o","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
		default:
			t.Error("unexpected model retry")
		}
		fmt.Fprint(w, "\n"+"data: [DONE]\n\n")
	}))
	defer api.Close()
	exe := script(t, s.dir, "engine", fmt.Sprintf("export OPENAI_BASE_URL='%s/v1'\nexec '%s' \"$@\"", api.URL, binary))
	write(t, filepath.Join(s.dir, "agent.env"), "OPENAI_API_KEY=unused-for-test\n")
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-4o\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	s.run("compose", "apply")
	config = strings.Replace(config, "chatgpt/gpt-5.6", "openai/gpt-4o", 1)
	config = strings.Replace(config, filepath.Join(s.dir, "provider"), exe, 1)
	write(t, s.run("connection", "path"), config)
	cmd := s.command(t.Context(), "run", "builder", "--json")
	cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":"actual-agent","project":"red","workspace_id":%q,"input":{"prompt":"Compare the SDK version."}}`, id))
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	q := pending(t, s)
	if q.Mode != "ro" || q.Volume != "sdk" || q.RequestID != "actual-agent" || calls.Load() != 1 {
		t.Fatal("unexpected permission or extra model turn", q)
	}
	s.run("approve", q.ID)
	if err := cmd.Wait(); err != nil || calls.Load() != 2 {
		t.Fatal(out.String(), err)
	}
	contains(t, out.String(), `"done"`)
	if data, err := os.ReadFile(filepath.Join(root, "checked-by-agent")); err != nil || string(data) != "fixture" {
		t.Fatal("missing comparison", err)
	}
}
