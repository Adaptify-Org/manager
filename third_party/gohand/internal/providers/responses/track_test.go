package responses

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

// _StallWatch.ended: a clean end of the body after the watch fired reads as the stall.
func TestStallWatchEnded(t *testing.T) {
	w := newStallWatch(newTracker(newAgent(nil)), 1)
	if err := w.ended(); err != nil {
		t.Fatalf("not fired: %v", err)
	}
	w.fired.Store(true)
	err := w.ended()
	var ss *common.StreamStalled
	if !errors.As(err, &ss) || err.Error() != "only keep-alives and no reply data for 1 s" {
		t.Fatalf("%v", err)
	}
	// through the line iterator: EOF after a fired watch is the stall, EOF otherwise stays EOF
	next := func() ([]byte, error) { return nil, ioEOF() }
	if _, err := w.Lines(next)(); !errors.As(err, &ss) {
		t.Fatalf("lines after fire: %v", err)
	}
	w2 := newStallWatch(newTracker(newAgent(nil)), 1)
	if _, err := w2.Lines(next)(); err != ioEOF() {
		t.Fatalf("lines clean end: %v", err)
	}
}

// _TrackedNetStream: a connection is registered when made, and the call's abort cuts it; a cancelled call cuts the
// socket on arrival and gets the "cancelled" error.
func TestTrackedConn(t *testing.T) {
	a := newAgent(nil)
	tr := newTracker(a)
	c1, c2 := net.Pipe()
	defer c2.Close()
	tc, err := newTrackedConn(c1, time.Second, tr.Track)
	if err != nil {
		t.Fatal(err)
	}
	tr.Abort()
	if _, err := tc.Write([]byte("x")); err == nil {
		t.Fatal("write on an aborted connection succeeded")
	}
	d1, d2 := net.Pipe()
	defer d2.Close()
	if _, err := newTrackedConn(d1, time.Second, tr.Track); err == nil || err.Error() != "cancelled" {
		t.Fatalf("a connection made after the abort: %v", err)
	}
	if _, err := d1.Write([]byte("x")); err == nil {
		t.Fatal("the late connection was not cut")
	}
}

// _abortable_opener: sockets of a call that has no response headers yet are cut by the stall watch / cancel.
func TestAbortableClientCutsBeforeHeaders(t *testing.T) {
	release := make(chan struct{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	defer close(release)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { <-release; c.Close() }()
		}
	}()
	tr := newTracker(newAgent(nil))
	done := make(chan error, 1)
	go func() {
		req, _ := http.NewRequest("GET", "http://"+ln.Addr().String()+"/", nil)
		resp, err := newClient(tr, 30*time.Second).Do(req)
		if err == nil {
			resp.Body.Close()
		}
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	tr.Abort()
	select {
	case err := <-done:
		if err == nil || strings.Contains(err.Error(), "timeout") {
			t.Fatalf("%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("abort did not cut the call waiting for headers")
	}
}

// A WebSocket that only pings is cut by the stall watch (limit = 4 x stream_idle_timeout), as a retry, not as the
// fallback to HTTP.
func TestSendWebSocketStall(t *testing.T) {
	srv := wsServer(t, func(w *wsConn, _ http.Header) {
		w.readJSON(t)
		w.sendJSON(completedEvents(0, "x")[0])
		for i := 0; i < 200; i++ {
			w.send(9, []byte("ka"))
			time.Sleep(20 * time.Millisecond)
		}
	}, func(http.ResponseWriter, *http.Request) { t.Error("HTTP used") })
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "mid_turn_steering", true, "stream_idle_timeout_ms", 100)) // stall limit 0.4 s
	a.steerable = true
	start := time.Now()
	_, err := Responses{}.Send(a, "", "api")
	var si *common.StreamInterrupted
	if !errors.As(err, &si) || !strings.Contains(err.Error(), "the WebSocket stalled: only keep-alives and no reply data for 0.4 s") ||
		time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}
