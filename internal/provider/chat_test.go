package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestChatLoop(t *testing.T) {
	var calls, catalogs atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			catalogs.Add(1)
			if r.Header.Get("Authorization") != "Bearer fixture" {
				t.Error("catalog authentication")
			}
			fmt.Fprint(w, `{"data":[{"id":"other","context_window":9},{"id":"test-model","context_length":4567}]}`)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected request")
		}
		var req struct {
			Model    string
			Messages []message
			Tools    []json.RawMessage
			Parallel *bool `json:"parallel_tool_calls"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "test-model" {
			t.Error("unexpected model")
			w.WriteHeader(400)
			return
		}
		m := req.Messages
		switch calls.Add(1) {
		case 1:
			if len(m) != 2 || m[0].Role != "system" || !strings.Contains(m[0].Content, "fresh signal") || m[1].Role != "user" || m[1].Content != "question" || len(req.Tools) != 1 || req.Parallel == nil || *req.Parallel {
				t.Error("wrong initial payload")
			}
			fmt.Fprint(w, `{"usage":{"prompt_tokens":137,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":120}},"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":"Checking the data.","tool_calls":[{"id":"abc","type":"function","function":{"name":"read","arguments":"{\"input\":\"data\"}"}}]}}]}`)
		case 2:
			if len(req.Tools) != 0 || len(m) != 4 || m[1].Role != "system" || !strings.Contains(m[1].Content, "Context (last input): 137 / 4567 tokens") ||
				m[0].Role != "user" || m[0].Content != "question" || m[2].Role != "assistant" || m[2].Content != "Checking the data." || len(m[2].Calls) != 1 || m[2].Calls[0].ID != "abc" ||
				m[3].Role != "tool" || m[3].CallID != "abc" || m[3].Content != "observation" {
				t.Error("wrong tool replay")
			}
			fmt.Fprint(w, `{"usage":{"prompt_tokens":231,"completion_tokens":500},"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"first answer"}}]}`)
		case 3:
			if len(m) != 6 || m[4].Role != "system" || !strings.Contains(m[4].Content, "Context (last input): 231 / 4567 tokens") || m[0].Role != "user" || m[0].Content != "question" ||
				m[1].Role != "assistant" || m[1].Content != "Checking the data." || len(m[1].Calls) != 1 || m[1].Calls[0].ID != "abc" || m[1].Calls[0].Function.Arguments != `{"input":"data"}` ||
				m[2].Role != "tool" || m[2].CallID != "abc" || m[2].Content != "observation" || m[3].Content != "first answer" || m[3].Role != "assistant" || m[5].Role != "user" || m[5].Content != "follow-up" || len(req.Tools) != 1 {
				t.Error("lost ordered tool history")
			}
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"second answer"}}]}`)
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	model, err := Chat(server.URL+"/v1/", "fixture", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	signals := []string{"fresh signal"}
	h := harness.Harness{Model: model, Signals: func() []string { return signals }, Boundaries: harness.Boundaries{MaxToolCalls: 1}, Tools: harness.Tools{"read": func(_ context.Context, s string) (string, error) {
		if s != "data" {
			t.Fatal(s)
		}
		signals = nil
		return "observation", nil
	}}}
	for i, q := range []string{"question", "follow-up"} {
		if got, err := h.Turn(t.Context(), q); err != nil || got != []string{"first answer", "second answer"}[i] {
			t.Fatal(got, err)
		}
	}
	if catalogs.Load() != 1 || h.LastInput() != (harness.Tokens{Window: 4567}) {
		t.Fatal("stale usage or repeated lookup", h.LastInput(), catalogs.Load())
	}
}

func TestChatBoundary(t *testing.T) {
	for _, base := range []string{"http://example.org/v1", "https://foo:secret@example.com", "https://example.com/v1?key=x", "/relative"} {
		if _, err := Chat(base, "fixture", "test-model"); err == nil {
			t.Fatal("accepted unsafe endpoint")
		}
	}
	for _, status := range []int{307, 503, 200} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/elsewhere" {
					t.Error("followed redirect")
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(status)
				fmt.Fprint(w, "sensitive response")
			}))
			defer server.Close()
			model, err := Chat(server.URL, "fixture", "test-model")
			if err != nil {
				t.Fatal(err)
			}
			_, err = model(t.Context(), harness.Request{Prompt: "private"})
			if err == nil || strings.Contains(err.Error(), "sensitive") || status == 200 && !errors.Is(err, harness.ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
}

func TestContextNoteRole(t *testing.T) {
	r := harness.Request{Context: harness.Context{{Prompt: "recent", Answer: "kept"}}, Note: "summary", Prompt: "now", Tools: []string{harness.CompactTool}}
	body := payload("test", r)
	m := body["messages"].([]message)
	if len(m) != 4 || m[0].Role != "assistant" || m[0].Content != "summary" || m[1].Role != "user" || m[1].Content != "recent" || m[3].Content != "now" {
		t.Fatal(m)
	}
	tools, err := json.Marshal(body["tools"])
	if err != nil || !strings.Contains(string(tools), harness.CompactHelp) {
		t.Fatal(err, string(tools))
	}
}

func TestClassicTelemetryPrefix(t *testing.T) {
	r := harness.Request{Prompt: "start", Signals: []string{"old"}}
	for _, id := range []string{"a", "b", "c"} {
		r.Results = append(r.Results, harness.Result{Call: harness.Call{ID: id, Name: "read"}, Output: id})
	}
	before := payload("test", r)["messages"].([]message)
	r.Signals = []string{"new"}
	r.Results = append(r.Results, harness.Result{Call: harness.Call{ID: "d", Name: "read"}, Output: "last"})
	after := payload("test", r)["messages"].([]message)
	a, _ := json.Marshal(before[:5])
	b, _ := json.Marshal(after[:5])
	if string(a) != string(b) || before[5].Role != "system" || after[7].Role != "system" || after[8].Calls[0].ID != "d" || after[9].CallID != "d" {
		t.Fatal("changed reusable prefix or split tool pair")
	}
}
