package anthropic

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func agentFor(url string, extra string) *fakeAgent {
	cfg := jsonx.MustUnmarshal(`{"model": "claude-opus-5-5", "api_base": "` + url + `"` + extra + `}`).(Obj)
	return &fakeAgent{cfg: cfg, items: []any{jsonx.MustUnmarshal(`{"role":"user","content":[{"type":"text","text":"go"}]}`)},
		prompt: "P", tools: []any{toolSpec}}
}

const okStream = `event: message_start
data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"x","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`

func TestNoKeySaysWhichVariable(t *testing.T) {
	a := agentFor("https://api.anthropic.com/", "")
	_, err := Provider{}.Send(a, "", "model")
	var hs *HTTPStatusError
	if !errors.As(err, &hs) || hs.Status != 401 || !strings.Contains(hs.Body, "set ANTHROPIC_API_KEY") {
		t.Fatalf("got %v", err)
	}
	a = agentFor("https://gw.example", "")
	_, err = Provider{}.Send(a, "", "model")
	if !errors.As(err, &hs) || !strings.Contains(hs.Body, `name the variable that holds the key`) {
		t.Fatalf("got %v", err)
	}
}

func TestConnectionRefused(t *testing.T) {
	_, err := Provider{}.Send(agentFor("http://127.0.0.1:1", ""), "k", "model")
	var ce *ConnectionError
	if !errors.As(err, &ce) || !strings.HasPrefix(ce.Msg, "Anthropic API connection failed: Connection error.") {
		t.Fatalf("got %v", err)
	}
}

func TestGzipBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			t.Error("no gzip accepted")
		}
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write([]byte(okStream))
		z.Close()
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(b.Bytes())
	}))
	defer srv.Close()
	r, err := Provider{}.Send(agentFor(srv.URL, ""), "k", "model")
	if err != nil || get(r, "stop_reason") != "end_turn" {
		t.Fatalf("%v %v", r, err)
	}
}

func TestSilentStreamTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	start := time.Now()
	_, err := Provider{}.Send(agentFor(srv.URL, `, "stream_idle_timeout_ms": 200`), "k", "model")
	var te *TimeoutError
	if !errors.As(err, &te) || time.Since(start) > 3*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}

func TestKeepAlivesOnlyStall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		for i := 0; i < 100; i++ {
			if _, err := io.WriteString(w, "event: ping\ndata: {\"type\": \"ping\"}\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()
	start := time.Now()
	_, err := Provider{}.Send(agentFor(srv.URL, `, "stream_idle_timeout_ms": 100`), "k", "model")
	var ss *StreamStalled
	if !errors.As(err, &ss) || time.Since(start) > 3*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}

func TestCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	a := agentFor(srv.URL, "")
	a.cancel = errors.New("cancelled")
	_, err := Provider{}.Send(a, "k", "model")
	if err == nil || err.Error() != "cancelled" {
		t.Fatalf("got %v", err)
	}
}
