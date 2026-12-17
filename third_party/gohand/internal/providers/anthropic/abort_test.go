package anthropic

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Python's _hook_httpx_sockets lets Agent.cancel() close the sockets of the SDK's client, a connection still being made
// included. Send's counterpart is the context behind SetAbort: calling the registered function must end a call that
// is waiting for response headers.
func TestAbortCutsCallWaitingForHeaders(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	a := agentFor(srv.URL, "")
	done := make(chan error, 1)
	go func() { _, err := Provider{}.Send(a, "k", "model"); done <- err }()
	var abort func()
	for i := 0; i < 500 && abort == nil; i++ {
		time.Sleep(10 * time.Millisecond)
		abort = a.aborter()
	}
	if abort == nil {
		t.Fatal("Send never registered an abort function")
	}
	abort()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("aborted call returned no error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("abort did not end the call")
	}
}
