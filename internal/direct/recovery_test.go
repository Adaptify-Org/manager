package direct

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"manager/internal/harness"
)

// Verifies: S2.7.6. Recovery resumes only the transport, not the turn or
// a previous shell command. A new rejection needs a new operator decision.
func TestRecoverGatewayGrant(t *testing.T) {
	var calls, tools atomic.Int32
	var failed string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("changed signer")
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, batch("fixture operation"))
		case 2:
			failed = string(body)
			if !strings.Contains(failed, "one result") || !strings.Contains(failed, "follow-up") {
				t.Error("missing paired tool result or steering")
			}
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(503)
			io.WriteString(w, `{"error":{"code":"server_error","message":"auth_unavailable: do-not-display invalid_grant"}}`)
		case 3:
			if string(body) != failed {
				t.Error("changed failed request")
			}
			w.WriteHeader(401)
			io.WriteString(w, `{"error":{"message":"private account"}}`)
		case 4:
			if string(body) != failed {
				t.Error("changed second retry")
			}
			io.WriteString(w, doneReply)
		default:
			t.Error("unexpected request")
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	c := &conversation{Harness: &harness.Harness{Boundaries: harness.Boundaries{MaxToolCalls: 4}}, live: true, modelID: "fixture", engine: &engine{protocol: "openai-chat", base: server.URL + "/v1", key: "fixture-key", state: &engineState{}, lookup: func(context.Context) int64 { return 8192 }}, terminal: func(context.Context, *Chat) error { return nil }}
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { tools.Add(1); return "one result", nil }}
	chat := &Chat{c: c}
	chat.Queue("follow-up")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	paused := make(chan *SignInPause, 3)
	done := make(chan error, 1)
	go func() {
		answer, err := chat.Submit(ctx, "initial", func(u Update) {
			if u.SignIn != nil {
				paused <- u.SignIn
			}
		})
		if err == nil && answer != "finished" {
			err = errors.New("no answer")
		}
		done <- err
	}()
	var previous *SignInPause
	for i, status := range []int{503, 401} {
		select {
		case p := <-paused:
			if p.Status != status || p.InvalidGrant != (status == 503) || p == previous || tools.Load() != 1 || calls.Load() != int32(i+2) {
				t.Fatal(status, calls.Load(), tools.Load())
			}
			if previous != nil {
				previous.Retry()
			}
			if i == 0 {
				chat.Queue("not part of retry")
			}
			select {
			case <-paused:
				t.Fatal("retried without authorization")
			case err := <-done:
				t.Fatal("exited during pause", err)
			case <-time.After(60 * time.Millisecond):
			}
			p.Retry()
			previous = p
		case err := <-done:
			t.Fatal("expected pause", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if tools.Load() != 1 || calls.Load() != 4 || len(c.Context) != 1 || len(c.Context[0].Results) != 1 || strings.Count(c.Context[0].Prompt, "follow-up") != 1 || chat.Next() != "not part of retry" {
		t.Fatal("wrong history, queue or call count")
	}
}

// Verifies: S2.7.6.
func TestCancelSignInPause(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var p *SignInPause
	c := &conversation{report: func(u Update) { p = u.SignIn; cancel() }}
	if c.waitForSignIn(ctx, 503, true) || p == nil {
		t.Fatal("cancelled pause retried")
	}
	p.Retry()
	p.Retry()
	if c.waitForSignIn(ctx, 401, false) {
		t.Fatal("reused a stale decision")
	}
}
