package responses

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

func sseWrite(w http.ResponseWriter, objs ...*jsonx.Object) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, o := range objs {
		fmt.Fprintf(w, "data: %s\n\n", jsonx.MustMarshal(o, jsonx.Default))
	}
}

func msgItem(text string) *jsonx.Object {
	return jsonx.Obj("type", "message", "id", "msg1", "role", "assistant", "status", "completed",
		"content", []any{jsonx.Obj("type", "output_text", "text", text, "annotations", []any{})})
}

func completedEvents(k int, text string) []*jsonx.Object {
	rs := jsonx.Obj("type", "reasoning", "id", fmt.Sprintf("rs%d", k), "summary", []any{}, "encrypted_content", fmt.Sprintf("enc%d", k))
	resp := jsonx.Obj("id", fmt.Sprintf("resp%d", k), "status", "completed", "model", "fake", "output", []any{},
		"usage", jsonx.Obj("input_tokens", 1000+k, "output_tokens", 50))
	return []*jsonx.Object{
		jsonx.Obj("type", "response.created", "response", jsonx.Obj("id", fmt.Sprintf("resp%d", k))),
		jsonx.Obj("type", "response.output_item.done", "output_index", 0, "item", rs),
		jsonx.Obj("type", "response.output_item.done", "output_index", 1, "item", msgItem(text)),
		jsonx.Obj("type", "response.completed", "response", resp),
	}
}

func cfgFor(url string, kv ...any) *jsonx.Object {
	c := jsonx.Obj("api_base", url, "model", "fake")
	for i := 0; i+1 < len(kv); i += 2 {
		c.Set(kv[i].(string), kv[i+1])
	}
	return c
}

func userItems() []any {
	return []any{jsonx.Obj("type", "message", "role", "user", "content", []any{jsonx.Obj("type", "input_text", "text", "hello é")})}
}

func TestSendSSE(t *testing.T) {
	var gotBody string
	var gotHdr http.Header
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, gotHdr, gotPath = string(b), r.Header.Clone(), r.URL.Path
		sseWrite(w, completedEvents(0, "hi")...)
	}))
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL))
	a.items = userItems()
	want, _ := Responses{}.Body(a, false)
	resp, err := Responses{}.Send(a, "tok", "api")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/responses" || gotHdr.Get("Authorization") != "Bearer tok" || gotHdr.Get("Session_id") != "11111111-2222-3333-4444-555555555555" ||
		gotHdr.Get("Content-Type") != "application/json" || gotHdr.Get("User-Agent") != "fake-agent/1" {
		t.Errorf("path/headers: %s %v", gotPath, gotHdr)
	}
	if gotBody != jsonx.MustMarshal(want, jsonx.Default) {
		t.Errorf("body not byte-identical:\n%s", gotBody)
	}
	out := resp.Keys()
	_ = out
	o, _ := resp.Get("output")
	if len(o.([]any)) != 2 || common.Get(resp, "status") != "completed" {
		t.Errorf("resp: %s", dumps(t, resp))
	}
	if a.transport != "http" || len(a.sent) != 1 || len(a.events) != 4 {
		t.Errorf("agent state: %s %d %v", a.transport, len(a.sent), a.events)
	}
}

func TestSendJSONNoStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"r","status":"completed","output":[]}`)
	}))
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "stream", false))
	resp, err := Responses{}.Send(a, "", "api")
	if err != nil || common.Get(resp, "id") != "r" {
		t.Fatal(resp, err)
	}
}

func TestSendJSONUnfinishedAndErrorBody(t *testing.T) {
	for _, tc := range []struct{ body, kind string }{
		{`{"status":"in_progress","output":[]}`, "interrupted"},
		{`{"error":{"code":"quota","message":"m"}}`, "failure"},
		{`[1]`, "interrupted"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, tc.body)
		}))
		a := newAgent(cfgFor(srv.URL, "stream", false))
		_, err := Responses{}.Send(a, "", "api")
		srv.Close()
		var sf *common.StreamFailure
		var si *common.StreamInterrupted
		if tc.kind == "failure" && !errors.As(err, &sf) || tc.kind == "interrupted" && !errors.As(err, &si) {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}

func TestSendHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(429)
		fmt.Fprint(w, "{\"error\":\"slow \xff\"}")
	}))
	defer srv.Close()
	_, err := Responses{}.Send(newAgent(cfgFor(srv.URL)), "", "api")
	var he *common.HTTPStatusError
	if !errors.As(err, &he) || he.Status != 429 || he.RetryAfter == nil || *he.RetryAfter != 3 || !strings.Contains(he.Body, "�") {
		t.Fatalf("%#v %v", he, err)
	}
}

func TestSendStreamFailureUsesHeaderRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		sseWrite(w, jsonx.Obj("type", "response.failed", "response", jsonx.Obj("error", jsonx.Obj("code", "server_error", "message", "x"))))
	}))
	defer srv.Close()
	_, err := Responses{}.Send(newAgent(cfgFor(srv.URL)), "", "api")
	var sf *common.StreamFailure
	if !errors.As(err, &sf) || sf.RetryAfter == nil || *sf.RetryAfter != 7 || sf.Code != "server_error" {
		t.Fatalf("%v", err)
	}
}

func TestSendInterrupted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sseWrite(w, completedEvents(0, "x")[:3]...)
	}))
	defer srv.Close()
	_, err := Responses{}.Send(newAgent(cfgFor(srv.URL)), "", "api")
	var si *common.StreamInterrupted
	if !errors.As(err, &si) {
		t.Fatalf("%v", err)
	}
}

func TestSendStallOnKeepalives(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for i := 0; i < 100; i++ {
			fmt.Fprint(w, ": keepalive\n\ndata: {\"type\": \"ping\"}\n\n")
			fl.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "stream_idle_timeout_ms", 100)) // stall limit 0.4 s
	start := time.Now()
	_, err := Responses{}.Send(a, "", "api")
	var ss *common.StreamStalled
	if !errors.As(err, &ss) || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

func TestSendSilentTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	a := newAgent(cfgFor(srv.URL, "stream_idle_timeout_ms", 150))
	_, err := Responses{}.Send(a, "", "api")
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("%v", err)
	}
}

func TestCancelAbortsCall(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	a := newAgent(cfgFor(srv.URL))
	done := make(chan error, 1)
	go func() { _, err := Responses{}.Send(a, "", "api"); done <- err }()
	for i := 0; i < 100; i++ {
		a.mu.Lock()
		f := a.abort
		a.mu.Unlock()
		if f != nil {
			time.Sleep(50 * time.Millisecond)
			f()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("want an error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("abort did not unblock the call")
	}
}

// ---- WebSocket ------------------------------------------------------------------------------------------------

type wsConn struct {
	c  net.Conn
	br *bufio.Reader
	mu sync.Mutex
}

func (w *wsConn) readFrame() (op byte, payload []byte, err error) {
	h := make([]byte, 2)
	if _, err = io.ReadFull(w.br, h); err != nil {
		return
	}
	op = h[0] & 0xF
	n := int(h[1] & 0x7F)
	if n == 126 {
		b := make([]byte, 2)
		io.ReadFull(w.br, b)
		n = int(binary.BigEndian.Uint16(b))
	} else if n == 127 {
		b := make([]byte, 8)
		io.ReadFull(w.br, b)
		n = int(binary.BigEndian.Uint64(b))
	}
	mask := make([]byte, 4)
	if h[1]&0x80 != 0 {
		io.ReadFull(w.br, mask)
	}
	payload = make([]byte, n)
	_, err = io.ReadFull(w.br, payload)
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return
}

func (w *wsConn) send(op byte, p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	hd := []byte{0x80 | op}
	switch {
	case len(p) < 126:
		hd = append(hd, byte(len(p)))
	default:
		hd = append(hd, 126, byte(len(p)>>8), byte(len(p)))
	}
	w.c.Write(append(hd, p...))
}

func (w *wsConn) sendJSON(o *jsonx.Object) { w.send(1, []byte(jsonx.MustMarshal(o, jsonx.Default))) }

func (w *wsConn) readJSON(t *testing.T) *jsonx.Object {
	op, p, err := w.readFrame()
	if err != nil || op != 1 {
		t.Errorf("ws read: op %d err %v", op, err)
		return jsonx.NewObject()
	}
	v, _ := jsonx.Unmarshal(string(p))
	return v.(*jsonx.Object)
}

// wsServer upgrades requests carrying Upgrade: websocket and hands the connection to serve; other requests go to
// plain.
func wsServer(t *testing.T, serve func(*wsConn, http.Header), plain http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			plain(w, r)
			return
		}
		c, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			base64.StdEncoding.EncodeToString(sum[:]))
		rw.Flush()
		serve(&wsConn{c: c, br: rw.Reader}, r.Header)
	}))
}

func TestSendWebSocketPlain(t *testing.T) {
	var req *jsonx.Object
	var hdr http.Header
	srv := wsServer(t, func(w *wsConn, h http.Header) {
		hdr = h
		req = w.readJSON(t)
		w.send(9, []byte("p")) // ping is answered, not delivered
		for _, e := range completedEvents(0, "ws hi") {
			w.sendJSON(e)
		}
		time.Sleep(50 * time.Millisecond)
	}, func(http.ResponseWriter, *http.Request) { t.Error("HTTP used") })
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "mid_turn_steering", true))
	a.steerable = true
	a.items = userItems()
	resp, err := Responses{}.Send(a, "tok", "api")
	if err != nil {
		t.Fatal(err)
	}
	if common.Get(req, "type") != "response.create" || common.Get(req, "stream") != nil || common.Get(req, "model") != "fake" {
		t.Errorf("request: %s", dumps(t, req))
	}
	if hdr.Get("Authorization") != "Bearer tok" || a.transport != "websocket" {
		t.Errorf("hdr %v transport %s", hdr, a.transport)
	}
	o := common.Get(resp, "output").([]any)
	st := common.Get(resp, "_steered").([]any)
	if len(o) != 2 || len(st) != 0 || common.Get(resp, "status") != "completed" {
		t.Errorf("resp: %s", dumps(t, resp))
	}
	if a.getSteer() != nil {
		t.Error("steer hook left set")
	}
}

func TestSendWebSocketSteer(t *testing.T) {
	var steerMsg *jsonx.Object
	srv := wsServer(t, func(w *wsConn, _ http.Header) {
		w.readJSON(t)
		ev := completedEvents(0, "first")
		w.sendJSON(ev[0]) // response.created: id resp0
		steerMsg = w.readJSON(t)
		w.sendJSON(jsonx.Obj("type", "response.steer.accepted"))
		w.sendJSON(ev[1])
		w.sendJSON(ev[2])
		w.sendJSON(ev[3])
		for _, e := range completedEvents(1, "second") {
			w.sendJSON(e)
		}
		time.Sleep(50 * time.Millisecond)
	}, func(http.ResponseWriter, *http.Request) { t.Error("HTTP used") })
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "mid_turn_steering", true))
	a.steerable = true
	a.onEvent = func(kind string, d *jsonx.Object) {
		if kind == "response.created" && common.Get(common.Obj(common.Get(d, "response")), "id") == "resp0" {
			if f := a.getSteer(); f == nil || !f("please é") {
				t.Error("steer rejected")
			}
		}
	}
	resp, err := Responses{}.Send(a, "", "api")
	if err != nil {
		t.Fatal(err)
	}
	if common.Get(steerMsg, "type") != "response.steer" || common.Get(steerMsg, "previous_response_id") != "resp0" || common.Get(steerMsg, "input") != "please é" {
		t.Errorf("steer: %s", dumps(t, steerMsg))
	}
	st := common.Get(resp, "_steered").([]any)
	o := common.Get(resp, "output").([]any)
	if len(st) != 1 || st[0] != "please é" || len(o) != 5 || common.Get(resp, "id") != "resp1" || len(a.accounted) != 1 {
		t.Errorf("resp: %s accounted %d", dumps(t, resp), len(a.accounted))
	}
	if typ(o[2]) != "message" || common.Get(o[2].(*jsonx.Object), "role") != "user" {
		t.Errorf("steered message not in place: %s", dumps(t, o))
	}
}

func TestSendWebSocketRefusedFallsBack(t *testing.T) {
	for _, tc := range []struct {
		status   int
		fallback bool
	}{{400, true}, {403, true}, {429, false}, {500, false}, {401, false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, "nope")
				return
			}
			sseWrite(w, completedEvents(0, "http")...)
		}))
		a := newAgent(cfgFor(srv.URL, "mid_turn_steering", true))
		a.steerable = true
		resp, err := Responses{}.Send(a, "", "api")
		srv.Close()
		if tc.fallback {
			if err != nil || len(a.fallbacks) != 1 || a.transport != "http" || common.Get(resp, "id") != "resp0" {
				t.Errorf("%d: %v %v %s", tc.status, err, a.fallbacks, a.transport)
			}
		} else {
			var he *common.HTTPStatusError
			if !errors.As(err, &he) || he.Status != tc.status || he.RetryAfter == nil || *he.RetryAfter != 2 || he.Body != "nope" {
				t.Errorf("%d: %v", tc.status, err)
			}
		}
	}
}

func TestSendWebSocketClosedMidResponse(t *testing.T) {
	srv := wsServer(t, func(w *wsConn, _ http.Header) {
		w.readJSON(t)
		w.sendJSON(completedEvents(0, "x")[0])
		w.send(8, []byte{0x03, 0xe8, 'b', 'y', 'e'})
		time.Sleep(50 * time.Millisecond)
	}, func(http.ResponseWriter, *http.Request) {})
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "mid_turn_steering", true))
	a.steerable = true
	_, err := Responses{}.Send(a, "", "api")
	var si *common.StreamInterrupted
	if !errors.As(err, &si) || !strings.Contains(err.Error(), "closed by the server (1000) bye") {
		t.Fatalf("%v", err)
	}
}

func TestSendWebSocketFailedEvent(t *testing.T) {
	srv := wsServer(t, func(w *wsConn, _ http.Header) {
		w.readJSON(t)
		w.sendJSON(jsonx.Obj("type", "error", "code", "bad", "message", "m"))
		time.Sleep(50 * time.Millisecond)
	}, func(http.ResponseWriter, *http.Request) {})
	defer srv.Close()
	a := newAgent(cfgFor(srv.URL, "mid_turn_steering", true))
	a.steerable = true
	_, err := Responses{}.Send(a, "", "api")
	var sf *common.StreamFailure
	if !errors.As(err, &sf) || sf.Code != "bad" || sf.Body != `{"type": "error", "code": "bad", "message": "m"}` {
		t.Fatalf("%v", err)
	}
}
