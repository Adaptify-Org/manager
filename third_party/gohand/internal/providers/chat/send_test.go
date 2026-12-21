package chat

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

type fakeServer struct {
	*httptest.Server
	mu       sync.Mutex
	Requests []*Object
	Headers  []http.Header
	Paths    []string
}

// script entries: func(body *Object, w http.ResponseWriter)
func newFake(t *testing.T, script ...func(body *Object, w http.ResponseWriter)) *fakeServer {
	f := &fakeServer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		v, err := jsonx.Unmarshal(string(b))
		if err != nil {
			t.Errorf("bad request body: %v", err)
			return
		}
		f.mu.Lock()
		k := len(f.Requests)
		f.Requests = append(f.Requests, v.(*Object))
		f.Headers = append(f.Headers, r.Header.Clone())
		f.Paths = append(f.Paths, r.URL.Path)
		f.mu.Unlock()
		if k < len(script) {
			script[k](v.(*Object), w)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func sseReply(chunks ...any) func(*Object, http.ResponseWriter) {
	return func(_ *Object, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range chunks {
			if s, ok := c.(string); ok {
				fmt.Fprintf(w, "data: %s\n\n", s)
			} else {
				fmt.Fprintf(w, "data: %s\n\n", jsonx.MustMarshal(c, jsonx.Default))
			}
		}
		w.(http.Flusher).Flush()
	}
}

func agentFor(url string, cfg ...any) *SimpleAgent {
	c := obj("api_base", url+"/v1", "model", "some/model")
	for i := 0; i+1 < len(cfg); i += 2 {
		c.Set(cfg[i].(string), cfg[i+1])
	}
	return &SimpleAgent{Config: c, PromptText: "sys", UA: "freehand/test",
		Session:    "0123456789abcdef0123456789abcdef",
		Transcript: []any{obj("role", "user", "content", "hi")},
		ToolSpecs:  []any{obj("name", "bash", "description", "d", "parameters", obj("type", "object"))}}
}

func jv(s string) any { return jsonx.MustUnmarshal(s) }

func TestSendStreamsToolCallsAndReasoning(t *testing.T) {
	srv := newFake(t, sseReply(
		jv(`{"choices":[{"index":0,"delta":{"reasoning_content":"let me look"}}]}`),
		jv(`{"choices":[{"index":0,"delta":{"role":"assistant","content":"Checking."}}]}`),
		jv(`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_0_0","type":"function","function":{"name":"bash","arguments":"{\"com"}}]}}]}`),
		jv(`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"mand\": \"echo hi\"}"}}]}}]}`),
		jv(`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`),
		jv(`{"choices":[],"model":"m","usage":{"prompt_tokens":1000,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":800},"completion_tokens_details":{"reasoning_tokens":5}}}`),
		"[DONE]"))
	a := agentFor(srv.URL)
	out, err := Chat{}.Send(a, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if srv.Paths[0] != "/v1/chat/completions" {
		t.Fatal(srv.Paths)
	}
	if got := srv.Headers[0].Get("Authorization"); got != "Bearer tok" {
		t.Fatal(got)
	}
	if srv.Headers[0].Get("Accept-Encoding") != "identity" || srv.Headers[0].Get("User-Agent") != "freehand/test" {
		t.Fatal(srv.Headers[0])
	}
	req := srv.Requests[0]
	if so := getAny(req, "stream_options"); dumpS(so) != `{"include_usage": true}` {
		t.Fatal(dumpS(so))
	}
	msg := getAny(out, "output").(*Object)
	if getAny(msg, "reasoning_content") != "let me look" || getAny(msg, "content") != "Checking." {
		t.Fatal(dumpS(msg))
	}
	_, calls, _ := Chat{}.Digest(out, true)
	if len(calls) != 1 || getAny(calls[0], "arguments") != `{"command": "echo hi"}` {
		t.Fatal(dumpS(calls[0]))
	}
	u := getAny(out, "usage").(*Object)
	if dumpS(u) != `{"input_tokens": 1000, "input_tokens_details": {"cached_tokens": 800, "cache_write_tokens": 0}, "output_tokens": 30, "output_tokens_details": {"reasoning_tokens": 5}}` {
		t.Fatal(dumpS(u))
	}
	if len(a.Sent) != 1 || !a.Started {
		t.Fatal("Sending/ResponseStarted not called")
	}
}

func dumpS(v any) string { return jsonx.MustMarshal(v, jsonx.Default) }

func TestSendJSONReplyWhenServiceIgnoresStream(t *testing.T) {
	srv := newFake(t, func(_ *Object, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"model":"m","usage":{"prompt_tokens":3},"choices":[{"index":0,"message":{"role":"assistant","content":"json ok"},"finish_reason":"stop"}]}`)
	})
	a := agentFor(srv.URL, "request_extra", obj("reasoning", obj("effort", "low")))
	out, err := Chat{}.Send(a, "")
	if err != nil {
		t.Fatal(err)
	}
	if getAny(getAny(out, "output"), "content") != "json ok" || dumpS(getAny(srv.Requests[0], "reasoning")) != `{"effort": "low"}` {
		t.Fatal(dumpS(out))
	}
	if srv.Headers[0].Get("Authorization") != "" {
		t.Fatal("auth header sent without a token")
	}
}

func TestSendUnfinishedJSONIsInterrupted(t *testing.T) {
	srv := newFake(t, func(_ *Object, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"half"}}]}`)
	})
	_, err := Chat{}.Send(agentFor(srv.URL), "")
	if _, ok := err.(*StreamInterrupted); !ok {
		t.Fatalf("%T %v", err, err)
	}
}

func TestSendFallsBackWithoutStreamOptions(t *testing.T) {
	reject := func(_ *Object, w http.ResponseWriter) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":{"message":"Unknown parameter: stream_options"}}`)
	}
	srv := newFake(t, reject, sseReply(jv(`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`), "[DONE]"))
	a := agentFor(srv.URL)
	if _, err := (Chat{}).Send(a, "k"); err != nil {
		t.Fatal(err)
	}
	if !a.NoStreamOpt || len(srv.Requests) != 2 || hasKey(srv.Requests[1], "stream_options") || !hasKey(srv.Requests[0], "stream_options") {
		t.Fatal("stream_options fallback failed")
	}
}

func TestSendHTTPErrorCarriesStatusBodyAndRetryAfter(t *testing.T) {
	srv := newFake(t, func(_ *Object, w http.ResponseWriter) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(429)
		fmt.Fprint(w, "slow \xff down")
	})
	_, err := Chat{}.Send(agentFor(srv.URL), "k")
	he, ok := err.(*HTTPStatusError)
	if !ok || he.Status != 429 || he.Body != "slow � down" || he.RetryAfter == nil || *he.RetryAfter != 7 {
		t.Fatalf("%#v", err)
	}
}

func TestSendStreamErrorEventBecomesStreamFailureWithRetryHeader(t *testing.T) {
	srv := newFake(t, func(b *Object, w http.ResponseWriter) {
		w.Header().Set("Retry-After", "3")
		sseReply(jv(`{"error":{"code":"overloaded","message":"x"}}`))(b, w)
	})
	_, err := Chat{}.Send(agentFor(srv.URL), "k")
	sf, ok := err.(*StreamFailure)
	if !ok || sf.RetryAfter == nil || *sf.RetryAfter != 3 || !strings.HasPrefix(sf.Error(), "overloaded: ") {
		t.Fatalf("%#v", err)
	}
}

func TestSendNeedsAPIBase(t *testing.T) {
	a := agentFor("")
	a.Cfg().Set("api_base", "")
	_, err := Chat{}.Send(a, "")
	he, ok := err.(*HTTPStatusError)
	if !ok || he.Status != 400 || !strings.Contains(he.Body, "openai-chat needs api_base") {
		t.Fatalf("%#v", err)
	}
}

func TestSendOpenRouterSessionHeader(t *testing.T) {
	srv := newFake(t, sseReply(jv(`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`), "[DONE]"))
	a := agentFor(srv.URL)
	a.Cfg().Set("api_base", srv.URL+"/openrouter.ai/v1") // host stays 127.0.0.1: no header
	if _, err := (Chat{}).Send(a, ""); err != nil {
		t.Fatal(err)
	}
	if srv.Headers[0].Get("X-Session-Id") != "" {
		t.Fatal("session header sent to a non-OpenRouter host")
	}
	id, _ := normalizeUUID("{0123456789ABCDEF0123456789abcdef}")
	if id != "01234567-89ab-cdef-0123-456789abcdef" {
		t.Fatal(id)
	}
}

func TestSendStallOnKeepalivesOnly(t *testing.T) {
	srv := newFake(t, func(_ *Object, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 40; i++ {
			fmt.Fprint(w, ": keep-alive\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	})
	a := agentFor(srv.URL, "stream_idle_timeout_ms", int64(50)) // stall limit 4 x 50 ms
	_, err := Chat{}.Send(a, "")
	if _, ok := err.(*StreamStalled); !ok {
		t.Fatalf("%T %v", err, err)
	}
}

func TestSendAbortCancelsTheCall(t *testing.T) {
	block := make(chan struct{})
	srv := newFake(t, func(_ *Object, w http.ResponseWriter) { <-block })
	defer close(block)
	a := agentFor(srv.URL)
	go func() {
		for {
			a.mu.Lock()
			f := a.Abort
			a.mu.Unlock()
			if f != nil {
				f()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	t0 := time.Now()
	if _, err := (Chat{}).Send(a, ""); err == nil || time.Since(t0) > 3*time.Second {
		t.Fatalf("not cancelled: %v", err)
	}
}
