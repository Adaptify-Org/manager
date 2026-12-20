package chat

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

// KeepaliveGrace is providers.KEEPALIVE_GRACE.
const KeepaliveGrace = 4

// ResponseTimeout is providers.response_timeout: the per-operation socket timeout in seconds.
func ResponseTimeout(cfg *Object) float64 {
	v := getAny(cfg, "stream_idle_timeout_ms")
	var ms float64 = 300000
	if v != nil {
		f, ok := toFloat(v)
		if ok {
			ms = f
		}
	}
	return math.Max(0.001, ms/1000)
}

// StallTimeout is providers.stall_timeout: seconds a stream may carry keep-alives without reply data.
func StallTimeout(cfg *Object) float64 { return ResponseTimeout(cfg) * KeepaliveGrace }

var keepaliveData = regexp.MustCompile(`^data:[ \t\n\r\f\v]*\{[ \t\n\r\f\v]*"type"[ \t\n\r\f\v]*:[ \t\n\r\f\v]*"(?:ping|keepalive)"`)

// idleConn gives every read and write the socket timeout Python's urllib applies per operation.
type idleConn struct {
	net.Conn
	d time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	c.Conn.SetReadDeadline(time.Now().Add(c.d))
	return c.Conn.Read(p)
}

func (c idleConn) Write(p []byte) (int, error) {
	c.Conn.SetWriteDeadline(time.Now().Add(c.d))
	return c.Conn.Write(p)
}

func newTransport(d time.Duration) *http.Transport {
	dialer := &net.Dialer{Timeout: d}
	return &http.Transport{
		Proxy: common.ProxyFromEnv,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return idleConn{c, d}, nil
		},
		TLSHandshakeTimeout: d,
		DisableKeepAlives:   true,
		DisableCompression:  true,
		ForceAttemptHTTP2:   false,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
}

// stallWatch is _StallWatch: the idle limit of a stream counted in reply data rather than bytes.
type stallWatch struct {
	limit time.Duration
	seen  atomic.Int64
	fired atomic.Bool
	done  chan struct{}
	once  sync.Once
}

func (w *stallWatch) data() { w.seen.Store(time.Now().UnixNano()) }

func (w *stallWatch) line(raw []byte) {
	if bytes.HasPrefix(raw, []byte("data:")) && !keepaliveData.Match(raw) {
		w.data()
	}
}

func (w *stallWatch) start(abort func()) {
	w.data()
	go func() {
		for {
			left := time.Duration(w.seen.Load()) + w.limit - time.Duration(time.Now().UnixNano())
			if left > 0 {
				select {
				case <-w.done:
					return
				case <-time.After(left):
					continue
				}
			}
			select {
			case <-w.done:
				return
			default:
			}
			w.fired.Store(true)
			abort()
			return
		}
	}()
}

func (w *stallWatch) stop() { w.once.Do(func() { close(w.done) }) }

func (w *stallWatch) err() error {
	return &StreamStalled{fmt.Sprintf("only keep-alives and no reply data for %s s", fmtG(w.limit.Seconds()))}
}

// fmtG is Python's f"{x:g}".
func fmtG(f float64) string {
	s := fmt.Sprintf("%g", f)
	if strings.Contains(s, "e") {
		return s
	}
	return s
}

// normalizeUUID is str(uuid.UUID(s)).
func normalizeUUID(s string) (string, error) {
	h := strings.ToLower(s)
	h = strings.TrimPrefix(h, "urn:")
	h = strings.TrimPrefix(h, "uuid:")
	h = strings.Trim(h, "{}")
	h = strings.ReplaceAll(h, "-", "")
	if len(h) != 32 {
		return "", errors.New("ValueError: badly formed hexadecimal UUID string")
	}
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", errors.New("ValueError: badly formed hexadecimal UUID string")
		}
	}
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// post is providers._post: POST a JSON body; read a stream when one was asked for, else a JSON reply.
// The result is an assembled response (stream) or the decoded JSON value.
func (c Chat) post(agent Agent, url string, headers [][2]string, body *Object, read func(io.Reader, func([]byte)) (*Object, error)) (any, error) {
	payload, err := jsonx.Dumps(body)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(ResponseTimeout(agent.Cfg()) * float64(time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.SetAbort(cancel)
	defer agent.SetAbort(nil)

	req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for _, h := range headers {
		req.Header.Set(h[0], h[1])
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", agent.UserAgent())
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Close = true
	tr := newTransport(timeout)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	bodyLimit := io.LimitReader(resp.Body, 16<<20)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(bodyLimit)
		return nil, &HTTPStatusError{resp.StatusCode, decodeReplace(b), RetryAfter(resp.Header)}
	}
	agent.ResponseStarted()
	ctype := resp.Header.Get("Content-Type")
	if strings.Contains(ctype, "event-stream") || (truthy(getAny(body, "stream")) && !strings.Contains(ctype, "json")) {
		w := &stallWatch{limit: time.Duration(StallTimeout(agent.Cfg()) * float64(time.Second)), done: make(chan struct{})}
		w.start(cancel)
		out, err := read(bodyLimit, w.line)
		w.stop()
		if err != nil {
			var sf *StreamFailure
			var hs *HTTPStatusError
			if errors.As(err, &sf) {
				if sf.RetryAfter == nil {
					sf.RetryAfter = RetryAfter(resp.Header)
				}
				return nil, err
			}
			if errors.As(err, &hs) {
				return nil, err
			}
			if w.fired.Load() {
				return nil, w.err()
			}
			return nil, err
		}
		return out, nil
	}
	b, err := io.ReadAll(bodyLimit)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(b) {
		return nil, errors.New("UnicodeDecodeError: 'utf-8' codec can't decode the reply")
	}
	v, err := jsonx.Unmarshal(string(b))
	if err != nil {
		return nil, jsonx.PyDecodeError(err, string(b))
	}
	if _, managed := agent.Cfg().Get("manager"); managed {
		if o, ok := v.(*Object); ok && hasKey(o, "output") {
			return nil, &StreamInterrupted{"expected a Chat Completions response"}
		}
	}
	return v, nil
}

// Send is Chat.send: one model call; returns the normalized response or an error (HTTPStatusError, StreamFailure,
// StreamInterrupted, StreamStalled, or a transport error). token "" means no Authorization header.
func (c Chat) Send(agent Agent, token string) (*Object, error) {
	cfg := agent.Cfg()
	if !truthy(getAny(cfg, "api_base")) {
		return nil, &HTTPStatusError{Status: 400, Body: jsonx.MustMarshal(obj("error", obj("message",
			"openai-chat needs api_base, e.g. https://openrouter.ai/api/v1")), jsonx.Default)}
	}
	apiBase := pyStr(getAny(cfg, "api_base"))
	headers := [][2]string{{"Content-Type", "application/json"}}
	if token != "" {
		headers = append(headers, [2]string{"Authorization", "Bearer " + token})
	}
	host, err := Hostname(apiBase)
	if err != nil {
		return nil, err
	}
	if host == "openrouter.ai" || strings.HasSuffix(host, ".openrouter.ai") || truthy(getAny(cfg, "manager_session_header")) {
		id, err := normalizeUUID(agent.SessionID())
		if err != nil {
			return nil, err
		}
		headers = append(headers, [2]string{"x-session-id", id})
	}
	url := strings.TrimRight(apiBase, "/") + "/chat/completions"
	body, err := c.Body(agent)
	if err != nil {
		return nil, err
	}
	agent.Sending(body, "messages")
	read := func(r io.Reader, onRaw func([]byte)) (*Object, error) { return c.readStream(r, agent, onRaw) }
	out, err := c.post(agent, url, headers, body, read)
	if err != nil {
		var hs *HTTPStatusError
		if errors.As(err, &hs) && hs.Status == 400 && strings.Contains(hs.Body, "stream_options") && truthy(getAny(body, "stream_options")) {
			agent.SetNoStreamOptions(true)
			body, err = c.Body(agent)
			if err != nil {
				return nil, err
			}
			agent.Sending(body, "messages")
			out, err = c.post(agent, url, headers, body, read)
		}
		if err != nil {
			return nil, err
		}
	}
	if o, ok := out.(*Object); ok && hasKey(o, "output") && hasKey(o, "usage") { // assembled by read_stream
		return o, nil
	}
	// A service that ignored "stream" answers with one JSON response, which must be a finished one.
	d, err := CheckJSONReply(out, completeReply)
	if err != nil {
		return nil, err
	}
	reply := c.FromJSON(d)
	if _, managed := agent.Cfg().Get("manager"); managed {
		raw, _ := getAny(d, "usage").(*Object)
		captureUsage(reply, raw)
		choices := asList(getAny(d, "choices"))
		if len(choices) != 1 || getAny(getAny(choices[0], "message"), "role") != "assistant" || (len(asList(getAny(getAny(choices[0], "message"), "tool_calls"))) > 0 && getAny(choices[0], "finish_reason") != "tool_calls") {
			return nil, &StreamInterrupted{"invalid tool response"}
		}
	}
	return reply, nil
}

// completeReply is the predicate Chat.send passes to check_json_reply.
func completeReply(d *Object) bool {
	ch := asList(getAny(d, "choices"))
	if len(ch) == 0 {
		return false
	}
	c0, ok := orElse(ch[0], jsonx.NewObject()).(*Object)
	if !ok {
		return false
	}
	_, isObj := getAny(c0, "message").(*Object)
	return isObj && getAny(c0, "finish_reason") != nil
}

// CompleteReply exposes the completeness predicate for the golden tests.
func CompleteReply(d *Object) bool { return completeReply(d) }

// Keep absent counters distinct from reported zeros for Manager's footer.
func captureUsage(reply, raw *Object) {
	if raw == nil {
		return
	}
	usage := getAny(reply, "usage").(*Object)
	if !hasKey(raw, "prompt_tokens") {
		if n, ok := getAny(raw, "input_tokens").(int64); ok && n > 0 {
			usage.Set("input_tokens", n)
		}
	}
	if n, ok := getAny(getAny(raw, "completion_tokens_details"), "reasoning_tokens").(int64); ok {
		reply.Set("_manager_reasoning", n)
	}
	cached := getAny(getAny(raw, "prompt_tokens_details"), "cached_tokens")
	if cached == nil {
		cached = getAny(raw, "prompt_cache_hit_tokens")
	}
	if n, ok := cached.(int64); ok && n >= 0 {
		reply.Set("_manager_cached", n)
	}
}
