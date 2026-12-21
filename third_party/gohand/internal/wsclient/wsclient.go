// Package wsclient is a WebSocket client for the Responses API's WebSocket mode, standard library only: text frames
// of JSON in both directions; the handshake, masked client frames, fragmented server messages, ping and close.
// It mirrors freehand/runtime/wsclient.py.
package wsclient

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

const GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// HandshakeError: the server did not switch protocols; Status and Body are its HTTP answer.
type HandshakeError struct {
	Status  int
	Body    string
	Headers map[string]string // lower-case names
}

func (e *HandshakeError) Error() string { return fmt.Sprintf("HTTP %d", e.Status) }

// Closed: the connection ended (a close frame, or the socket went away).
type Closed struct{ Msg string }

func (e *Closed) Error() string { return e.Msg }

// DecodeError: a received message was not valid UTF-8 JSON (Python: ValueError).
type DecodeError struct{ Err error }

func (e *DecodeError) Error() string { return e.Err.Error() }
func (e *DecodeError) Unwrap() error { return e.Err }

// deadlineConn applies the socket timeout to every operation, like Python's settimeout.
type deadlineConn struct {
	net.Conn
	mu      sync.Mutex
	timeout time.Duration
}

func (c *deadlineConn) set(d time.Duration) { c.mu.Lock(); c.timeout = d; c.mu.Unlock() }
func (c *deadlineConn) get() time.Duration  { c.mu.Lock(); defer c.mu.Unlock(); return c.timeout }
func (c *deadlineConn) Read(b []byte) (int, error) {
	if t := c.get(); t > 0 {
		c.Conn.SetReadDeadline(time.Now().Add(t))
	}
	return c.Conn.Read(b)
}
func (c *deadlineConn) Write(b []byte) (int, error) {
	if t := c.get(); t > 0 {
		c.Conn.SetWriteDeadline(time.Now().Add(t))
	}
	return c.Conn.Write(b)
}

func seconds(s float64) time.Duration {
	if s > 1e9 {
		s = 1e9
	}
	return time.Duration(s * float64(time.Second))
}

// proxyFor returns an HTTP(S) proxy URL for host when configured and not bypassed by NO_PROXY.
func proxyFor(scheme, host string) *url.URL {
	if host == "" || host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return nil
	}
	order := []string{"http"}
	if scheme == "wss" || scheme == "https" {
		order = []string{"https", "http"}
	}
	for _, s := range order {
		u, err := http.ProxyFromEnvironment(&http.Request{URL: &url.URL{Scheme: s, Host: host}})
		if err == nil && u != nil && (u.Scheme == "http" || u.Scheme == "https") {
			return u
		}
	}
	return nil
}

func dial(host string, port int, timeout time.Duration, onSocket func(net.Conn) error) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return nil, osError(err)
	}
	dc := &deadlineConn{Conn: c, timeout: timeout}
	if onSocket != nil {
		if err := onSocket(dc); err != nil {
			c.Close()
			return nil, err
		}
	}
	return dc, nil
}

func connect(host string, port int, scheme string, timeout time.Duration, onSocket func(net.Conn) error) (net.Conn, error) {
	p := proxyFor(scheme, host)
	if p == nil {
		return dial(host, port, timeout, onSocket)
	}
	phost := p.Hostname()
	pport := 8080
	if p.Scheme == "https" {
		pport = 443
	}
	if ps := p.Port(); ps != "" {
		pport, _ = strconv.Atoi(ps)
	}
	raw, err := dial(phost, pport, timeout, onSocket)
	if err != nil {
		return nil, err
	}
	if p.Scheme == "https" {
		t := tls.Client(raw, &tls.Config{ServerName: phost})
		if err := t.Handshake(); err != nil {
			raw.Close()
			return nil, err
		}
		raw = t
	}
	authority := host + ":" + strconv.Itoa(port)
	if strings.Contains(host, ":") {
		authority = "[" + host + "]:" + strconv.Itoa(port)
	}
	req := []string{"CONNECT " + authority + " HTTP/1.1", "Host: " + authority}
	if p.User != nil {
		pw, _ := p.User.Password()
		req = append(req, "Proxy-Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte(p.User.Username()+":"+pw)))
	}
	if _, err := raw.Write([]byte(strings.Join(req, "\r\n") + "\r\n\r\n")); err != nil {
		raw.Close()
		return nil, err
	}
	var buf []byte
	one := make([]byte, 1)
	for !bytes.HasSuffix(buf, []byte("\r\n\r\n")) {
		// one byte at a time so no tunnel payload past the CONNECT header is consumed
		n, err := raw.Read(one)
		if n == 0 {
			raw.Close()
			if err != nil && !errors.Is(err, errEOF) {
				return nil, err
			}
			return nil, &Closed{"the proxy closed during CONNECT"}
		}
		buf = append(buf, one[0])
		if len(buf) > 65536 {
			raw.Close()
			return nil, &Closed{"proxy CONNECT response too large"}
		}
	}
	first := strings.SplitN(string(buf), "\r\n", 2)[0]
	parts := strings.Fields(first)
	code := 0
	if len(parts) > 1 {
		if n, err := strconv.Atoi(parts[1]); err == nil && isDigits(parts[1]) {
			code = n
		}
	}
	if code != 200 {
		raw.Close()
		if code == 0 {
			code = 502
		}
		return nil, &HandshakeError{Status: code, Body: first, Headers: map[string]string{}}
	}
	return raw, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// WebSocket is one client connection.
type WebSocket struct {
	conn     net.Conn
	dc       *deadlineConn
	sendMu   sync.Mutex
	buf      []byte
	closed   bool
	timeout  time.Duration
	closeOne sync.Once
}

// Dial opens url (ws/wss/http/https) with extra headers. timeout is the socket timeout once connected; the
// handshake uses min(timeout, handshakeTimeout) (both seconds). onSocket sees every socket opened (raw and TLS),
// and an error from it aborts the connection.
func Dial(rawURL string, headers [][2]string, timeout, handshakeTimeout float64, onSocket func(net.Conn) error) (*WebSocket, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	secure := u.Scheme == "wss" || u.Scheme == "https"
	host := u.Hostname()
	port := 80
	if secure {
		port = 443
	}
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	}
	ht := timeout
	if handshakeTimeout < ht {
		ht = handshakeTimeout
	}
	hd := seconds(ht)
	raw, err := connect(host, port, u.Scheme, hd, onSocket)
	if err != nil {
		return nil, err
	}
	ws := &WebSocket{conn: raw, timeout: seconds(timeout)}
	if secure {
		dc, ok := raw.(*deadlineConn)
		if !ok { // through an https proxy the conn is a tls.Conn: wrap it so the timeout applies
			dc = &deadlineConn{Conn: raw, timeout: hd}
		}
		t := tls.Client(dc, &tls.Config{ServerName: host})
		if err := t.Handshake(); err != nil {
			raw.Close()
			return nil, err
		}
		if onSocket != nil {
			if err := onSocket(t); err != nil {
				raw.Close()
				return nil, err
			}
		}
		ws.conn = t
		ws.dc = dc
	} else if dc, ok := raw.(*deadlineConn); ok {
		ws.dc = dc
	} else {
		ws.dc = &deadlineConn{Conn: raw}
		ws.conn = ws.dc
	}
	ws.dc.set(hd)
	if err := ws.handshake(u, headers); err != nil {
		ws.Close()
		return nil, err
	}
	ws.dc.set(ws.timeout)
	return ws, nil
}

func (w *WebSocket) handshake(u *url.URL, headers [][2]string) error {
	kb := make([]byte, 16)
	rand.Read(kb)
	key := base64.StdEncoding.EncodeToString(kb)
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	lines := []string{"GET " + path + " HTTP/1.1", "Host: " + u.Host, "Upgrade: websocket", "Connection: Upgrade",
		"Sec-WebSocket-Key: " + key, "Sec-WebSocket-Version: 13"}
	for _, h := range headers {
		lines = append(lines, h[0]+": "+h[1])
	}
	if _, err := w.conn.Write([]byte(strings.Join(lines, "\r\n") + "\r\n\r\n")); err != nil {
		return err
	}
	for !bytes.Contains(w.buf, []byte("\r\n\r\n")) {
		if err := w.fill(); err != nil {
			if errors.Is(err, errEOF) {
				return &Closed{"the connection closed during the handshake"}
			}
			return err
		}
	}
	i := bytes.Index(w.buf, []byte("\r\n\r\n"))
	head, rest := w.buf[:i], w.buf[i+4:]
	w.buf = append([]byte(nil), rest...)
	hl := strings.Split(latin1(head), "\r\n")
	got := map[string]string{}
	for _, h := range hl[1:] {
		k, v, _ := strings.Cut(h, ":")
		got[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	status := 0
	if f := strings.Fields(hl[0]); len(f) > 1 && isDigits(f[1]) {
		status, _ = strconv.Atoi(f[1])
	}
	if status != 101 {
		body := w.buf
		want, _ := strconv.Atoi(got["content-length"])
		for len(body) < want {
			var chunk [65536]byte
			n, err := w.conn.Read(chunk[:])
			if n == 0 || err != nil && n == 0 {
				break
			}
			body = append(body, chunk[:n]...)
		}
		w.Close()
		return &HandshakeError{Status: status, Body: decodeReplace(body), Headers: got}
	}
	sum := sha1.Sum([]byte(key + GUID))
	if got["sec-websocket-accept"] != base64.StdEncoding.EncodeToString(sum[:]) {
		w.Close()
		return &Closed{"the server's handshake did not match"}
	}
	return nil
}

var errEOF = errors.New("eof")

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// fill reads one chunk into the buffer; a clean end of stream is errEOF.
func (w *WebSocket) fill() error {
	var chunk [65536]byte
	n, err := w.conn.Read(chunk[:])
	if n > 0 {
		w.buf = append(w.buf, chunk[:n]...)
		return nil
	}
	if err == nil {
		return nil
	}
	if err.Error() == "EOF" {
		return errEOF
	}
	return osError(err)
}

func (w *WebSocket) read(n int) ([]byte, error) {
	for len(w.buf) < n {
		if err := w.fill(); err != nil {
			if errors.Is(err, errEOF) {
				return nil, &Closed{"the connection closed"}
			}
			return nil, err
		}
	}
	out := append([]byte(nil), w.buf[:n]...)
	w.buf = w.buf[n:]
	return out, nil
}

// SendJSON sends obj (a jsonx value) as one text frame, encoded like json.dumps.
func (w *WebSocket) SendJSON(obj any) error {
	s, err := jsonx.Dumps(obj)
	if err != nil {
		return err
	}
	return w.send(0x1, []byte(s))
}

func (w *WebSocket) send(opcode byte, data []byte) error {
	n := len(data)
	mask := make([]byte, 4)
	rand.Read(mask)
	var head []byte
	switch {
	case n < 126:
		head = []byte{0x80 | opcode, 0x80 | byte(n)}
	case n < 65536:
		head = []byte{0x80 | opcode, 0x80 | 126, 0, 0}
		binary.BigEndian.PutUint16(head[2:], uint16(n))
	default:
		head = make([]byte, 10)
		head[0], head[1] = 0x80|opcode, 0x80|127
		binary.BigEndian.PutUint64(head[2:], uint64(n))
	}
	frame := make([]byte, 0, len(head)+4+n)
	frame = append(frame, head...)
	frame = append(frame, mask...)
	frame = append(frame, maskBytes(data, mask)...)
	w.sendMu.Lock() // a steer is sent from another goroutine than the one reading
	defer w.sendMu.Unlock()
	if w.closed {
		return &Closed{"the connection is closed"}
	}
	_, err := w.conn.Write(frame)
	return osError(err)
}

// maskBytes is _mask: XOR with the 4-byte mask. Python switches between a generator (short payloads) and one big
// integer XOR (4096+ bytes) for speed; both give this result, which is all Go needs one loop for.
func maskBytes(data, mask []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = b ^ mask[i%4]
	}
	return out
}

// RecvJSON reads one message: the decoded JSON of a text message, nil for a binary one. Pings are answered,
// a close frame is a *Closed error.
func (w *WebSocket) RecvJSON() (any, error) {
	var message []byte
	var opcode byte
	for {
		hdr, err := w.read(2)
		if err != nil {
			return nil, err
		}
		b1, b2 := hdr[0], hdr[1]
		n := uint64(b2 & 0x7F)
		if n == 126 {
			x, err := w.read(2)
			if err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(x))
		} else if n == 127 {
			x, err := w.read(8)
			if err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(x)
		}
		var mask []byte
		if b2&0x80 != 0 {
			if mask, err = w.read(4); err != nil {
				return nil, err
			}
		}
		payload, err := w.read(int(n))
		if err != nil {
			return nil, err
		}
		if mask != nil {
			payload = maskBytes(payload, mask)
		}
		op := b1 & 0x0F
		switch op {
		case 0x9:
			if err := w.send(0xA, payload); err != nil {
				return nil, err
			}
			continue
		case 0xA:
			continue
		case 0x8:
			code := 0
			if len(payload) >= 2 {
				code = int(binary.BigEndian.Uint16(payload))
			}
			var reason []byte
			if len(payload) > 2 {
				reason = payload[2:]
			}
			return nil, &Closed{strings.TrimSpace(fmt.Sprintf("closed by the server (%d) %s", code, decodeReplace(reason)))}
		case 0x1, 0x2:
			opcode = op
		}
		message = append(message, payload...)
		if b1&0x80 != 0 {
			if opcode != 0x1 {
				return nil, nil
			}
			v, err := jsonx.UnmarshalBytes(message)
			if err != nil {
				return nil, &DecodeError{err}
			}
			return v, nil
		}
	}
}

// Close shuts the connection; it unblocks a read in another goroutine. Safe to call twice.
func (w *WebSocket) Close() error {
	w.sendMu.Lock()
	if w.closed {
		w.sendMu.Unlock()
		return nil
	}
	w.closed = true
	w.sendMu.Unlock()
	w.conn.Close()
	return nil
}

// IsTimeout reports whether err is a socket timeout.
func IsTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}
