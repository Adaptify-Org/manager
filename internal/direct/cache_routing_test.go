package direct

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCacheRoutingScope(t *testing.T) {
	const gateway = "http://localhost:9000/v1"
	t.Setenv("KB_OPENAI_BASE_URL", gateway)
	t.Setenv("KB_API_KEY_OPENAI", "gateway-key")
	for _, tc := range []struct {
		base, key, model string
		prompt, header   bool
	}{
		{chatGPTBase + "/", "fixture", "gpt-5.5", true, false},
		{"https://api.openai.com.invalid/v1", "fixture", "gpt-5.5", false, false},
		{"https://openrouter.ai/api/v1", "fixture", "anthropic/claude", false, true},
		{gateway, "other", "gpt-5.5", false, false},
		{gateway, "gateway-key", "openai/gpt-5.5", true, true},
		{gateway, "gateway-key", "claude-sonnet-4-6", false, true},
	} {
		p, h := cacheRouting(tc.base, tc.key, tc.model)
		if p != tc.prompt || h != tc.header {
			t.Errorf("%s %s: %v %v", tc.base, tc.model, p, h)
		}
	}
}

func TestGatewayWireRouting(t *testing.T) {
	for _, mode := range []string{"openai-chat", "openai-responses", "classic", "anthropic", "other-gateway", "other-responses", "unknown-endpoint"} {
		t.Run(mode, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var calls atomic.Int32
			ids := make(chan string, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/models" {
					io.WriteString(w, `{"data":[]}`)
					return
				}
				i := calls.Add(1)
				var body struct {
					Key     string          `json:"prompt_cache_key"`
					Control json.RawMessage `json:"cache_control"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				id := r.Header.Get("X-Session-Id")
				if mode == "openai-responses" {
					id = r.Header.Get("session_id")
				}
				normalized := strings.ReplaceAll(id, "-", "")
				switch mode {
				case "unknown-endpoint":
					if id != "" || body.Key != "" {
						t.Error("routing leaked to unknown endpoint")
					}
				case "anthropic", "other-gateway", "other-responses":
					if body.Key != "" {
						t.Error("unexpected OpenAI key")
					}
				default:
					if normalized != strings.ReplaceAll(body.Key, "-", "") {
						t.Error("inconsistent header and body key")
					}
				}
				ids <- normalized
				switch mode {
				case "openai-responses", "other-responses":
					output := `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"finished"}]}`
					if i == 1 {
						output = `{"type":"function_call","call_id":"cmd-1","name":"bash","arguments":"{\"command\":\"echo orange\",\"description\":\"Read label\"}"}`
					}
					fmt.Fprintf(w, `{"id":"resp-1","status":"completed","model":"fixture","output":[%s],"usage":{"input_tokens":60,"input_tokens_details":{"cached_tokens":30},"output_tokens":5}}`, output)
				case "anthropic":
					if !strings.Contains(string(body.Control), "ephemeral") {
						t.Error("lost native caching")
					}
					messagesFixture(w, i == 1)
				default:
					if i == 1 && mode == "classic" {
						io.WriteString(w, strings.Replace(batch("echo orange"), `"name":"bash"`, `"name":"shell"`, 1))
					} else if i == 1 {
						io.WriteString(w, batch("echo orange"))
					} else {
						io.WriteString(w, doneReply)
					}
				}
			}))
			defer srv.Close()
			base := srv.URL + "/v1"
			t.Setenv("KB_OPENAI_BASE_URL", base)
			t.Setenv("KB_API_KEY_OPENAI", "fixture-key")
			t.Setenv("MANAGER_BASE_URL", base)
			t.Setenv("MANAGER_API_KEY", "fixture-key")
			t.Setenv("MANAGER_MODEL", "gpt-5.5")
			t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
			opts := []string{"--shell"}
			switch mode {
			case "classic":
				opts = append(opts, "--classic")
			case "openai-responses", "anthropic":
				opts = append(opts, "--provider", mode)
			case "other-responses":
				opts = append(opts, "--provider", "openai-responses")
				fallthrough
			case "other-gateway":
				t.Setenv("MANAGER_MODEL", "claude-test")
			case "unknown-endpoint":
				t.Setenv("KB_OPENAI_BASE_URL", "")
			}
			for _, args := range [][]string{{"-p", "first"}, {"-c", "-p", "resume"}, {"-c", "--fork", "-p", "fork"}, {"-p", "new"}} {
				if err := Run(append(opts, args...)); err != nil {
					t.Fatal(err)
				}
			}
			if len(ids) != 5 {
				t.Fatalf("unexpected number of requests: %d", len(ids))
			}
			if mode == "unknown-endpoint" {
				return
			}
			first := <-ids
			if len(first) != 32 {
				t.Fatal("missing session routing")
			}
			if first != <-ids {
				t.Error("key rotated on tool result")
			}
			if first != <-ids {
				t.Error("key rotated on resume")
			}
			fork, fresh := <-ids, <-ids
			if fork == first || fresh == first || fork == fresh || len(fork) != 32 || len(fresh) != 32 {
				t.Fatal("session isolation")
			}
		})
	}
}
