package wsclient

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
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func serve(t *testing.T, f func(c io.ReadWriter, br *bufio.Reader)) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Refuse") != "" {
			w.Header().Set("Retry-After", "9")
			w.WriteHeader(503)
			fmt.Fprint(w, "busy")
			return
		}
		c, rw, _ := w.(http.Hijacker).Hijack()
		defer c.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + GUID))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		rw.Flush()
		f(c, rw.Reader)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/responses?x=1"
}

func frame(fin bool, op byte, p []byte) []byte {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	h := []byte{b0}
	switch {
	case len(p) < 126:
		h = append(h, byte(len(p)))
	case len(p) < 65536:
		h = append(h, 126, 0, 0)
		binary.BigEndian.PutUint16(h[2:], uint16(len(p)))
	default:
		h = append(h, 127, 0, 0, 0, 0, 0, 0, 0, 0)
		binary.BigEndian.PutUint64(h[2:], uint64(len(p)))
	}
	return append(h, p...)
}

func TestEchoLargeAndFragmented(t *testing.T) {
	url := serve(t, func(c io.ReadWriter, br *bufio.Reader) {
		h := make([]byte, 2)
		io.ReadFull(br, h)
		n := int(h[1] & 0x7F)
		if n == 127 {
			b := make([]byte, 8)
			io.ReadFull(br, b)
			n = int(binary.BigEndian.Uint64(b))
		}
		mask := make([]byte, 4)
		io.ReadFull(br, mask)
		p := make([]byte, n)
		io.ReadFull(br, p)
		for i := range p {
			p[i] ^= mask[i%4]
		}
		c.Write(frame(true, 1, p)) // echo
		c.Write(frame(false, 1, []byte(`{"a":`)))
		c.Write(frame(true, 9, []byte("pp"))) // ping between fragments
		c.Write(frame(true, 0, []byte(`"é"}`)))
		c.Write(frame(true, 2, []byte{1, 2})) // binary: nil
		c.Write(frame(true, 8, append([]byte{0x03, 0xe9}, "going away "...)))
		time.Sleep(50 * time.Millisecond)
	})
	ws, err := Dial(url, [][2]string{{"X-Test", "1"}}, 5, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	big := jsonx.Obj("s", strings.Repeat("é", 40000))
	if err := ws.SendJSON(big); err != nil {
		t.Fatal(err)
	}
	v, err := ws.RecvJSON()
	if err != nil || jsonx.MustMarshal(v, jsonx.Default) != jsonx.MustMarshal(big, jsonx.Default) {
		t.Fatalf("echo: %v", err)
	}
	v, err = ws.RecvJSON()
	if err != nil || jsonx.MustMarshal(v, jsonx.Default) != `{"a": "\u00e9"}` {
		t.Fatalf("fragmented: %s %v", jsonx.MustMarshal(v, jsonx.Default), err)
	}
	if v, err = ws.RecvJSON(); v != nil || err != nil {
		t.Fatalf("binary: %v %v", v, err)
	}
	_, err = ws.RecvJSON()
	var cl *Closed
	if !errors.As(err, &cl) || cl.Msg != "closed by the server (1001) going away" {
		t.Fatalf("close: %v", err)
	}
	if err := ws.SendJSON(1); err != nil {
		t.Log("send after close frame still allowed:", err)
	}
	ws.Close()
	if err := ws.SendJSON(1); !errors.As(err, &cl) {
		t.Fatalf("send after Close: %v", err)
	}
}

func TestHandshakeRefused(t *testing.T) {
	url := serve(t, func(io.ReadWriter, *bufio.Reader) {})
	_, err := Dial(url, [][2]string{{"X-Refuse", "1"}}, 5, 5, nil)
	var he *HandshakeError
	if !errors.As(err, &he) || he.Status != 503 || he.Body != "busy" || he.Headers["retry-after"] != "9" {
		t.Fatalf("%v", err)
	}
}

func TestReadTimeoutAndOnSocketAbort(t *testing.T) {
	url := serve(t, func(c io.ReadWriter, br *bufio.Reader) { time.Sleep(500 * time.Millisecond) })
	ws, err := Dial(url, nil, 0.1, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ws.RecvJSON(); !IsTimeout(err) {
		t.Fatalf("want timeout: %v", err)
	}
	ws.Close()
	_, err = Dial(url, nil, 1, 1, func(net.Conn) error { return errors.New("cancelled") })
	if err == nil || err.Error() != "cancelled" {
		t.Fatalf("onSocket abort: %v", err)
	}
}

// A refused connection reads like Python's OSError, which the agent logs; the cause stays reachable.
func TestDialErrorText(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	_, err := Dial("ws://"+addr+"/x", nil, 1, 1, nil)
	if err == nil || !strings.HasSuffix(err.Error(), "] Connection refused") || !strings.HasPrefix(err.Error(), "[Errno ") {
		t.Fatalf("%v", err)
	}
	var en syscall.Errno
	if !errors.As(err, &en) || en != syscall.ECONNREFUSED {
		t.Fatalf("cause lost: %v", err)
	}
	if e := osError(os.ErrDeadlineExceeded); e.Error() != "timed out" || !errors.Is(e, os.ErrDeadlineExceeded) {
		t.Fatalf("%v", e)
	}
}
