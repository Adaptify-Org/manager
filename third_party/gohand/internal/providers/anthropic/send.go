package anthropic

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// SDKVersion is the version of the Python SDK whose wire format is reproduced.
const SDKVersion = "1.17.0"

// PythonVersion is what the X-Stainless-Runtime-Version header claims (the oracle's interpreter).
var PythonVersion = "3.12.10"

// KeepAliveGrace: a connection with keep-alives gets this many times the silent one's limit.
const KeepAliveGrace = 4

// ResponseTimeout is Python's response_timeout(agent): the idle limit in seconds.
func ResponseTimeout(cfg Obj) float64 {
	v := get(cfg, "stream_idle_timeout_ms")
	ms := 300000.0
	if v != nil {
		switch x := v.(type) {
		case int64:
			ms = float64(x)
		case float64:
			ms = x
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
				ms = f
			}
		}
	}
	return math.Max(0.001, ms/1000)
}

func retryAfter(h http.Header) *float64 {
	raw := h.Get("Retry-After")
	if raw == "" {
		return nil
	}
	secs, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		t, err := http.ParseTime(raw)
		if err != nil {
			return nil
		}
		secs = float64(t.UnixNano())/1e9 - float64(time.Now().UnixNano())/1e9
	}
	if math.IsNaN(secs) || math.IsInf(secs, 0) {
		return nil
	}
	secs = math.Max(0, secs)
	return &secs
}

func decodeReplace(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			sb.WriteRune(utf8.RuneError)
		} else {
			sb.Write(b[:n])
		}
		b = b[n:]
	}
	return sb.String()
}

// statusBody is `json.dumps(exc.body) if it is a dict or list, else str(exc.body or exc.message)`.
func statusBody(body any, parsed bool, msg string) string {
	if parsed {
		switch body.(type) {
		case *jsonx.Object, []any:
			return dumps(body)
		}
		if truthy(body) {
			return pyStr(body)
		}
		return msg
	}
	return body.(string)
}

func httpErrorBody(status int, text string) string {
	text = strings.TrimSpace(text)
	if v, err := jsonx.Unmarshal(text); err == nil {
		return statusBody(v, true, "Error code: "+strconv.Itoa(status)+" - "+pyStr(v))
	}
	if text == "" {
		return "Error code: " + strconv.Itoa(status)
	}
	return text
}

func sseErrorBody(status int, data string) string {
	if v, err := jsonx.Unmarshal(data); err == nil {
		return statusBody(v, true, pyStr(v))
	}
	if data == "" {
		return "Error code: " + strconv.Itoa(status)
	}
	return data
}

type idleReader struct {
	r     io.Reader
	timer *time.Timer
	d     time.Duration
}

func (i *idleReader) Read(p []byte) (int, error) {
	i.timer.Reset(i.d)
	n, err := i.r.Read(p)
	i.timer.Stop()
	return n, err
}

func bodyReader(resp *http.Response) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))) {
	case "gzip", "x-gzip":
		return gzip.NewReader(resp.Body)
	case "deflate":
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			return nil, err
		}
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			return zr, nil
		}
		return flate.NewReader(bytes.NewReader(raw)), nil
	}
	return resp.Body, nil
}

func stainlessOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "MacOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	}
	return "Other:" + runtime.GOOS
}

func stainlessArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "arm64"
	case "386":
		return "x32"
	}
	return "other:" + runtime.GOARCH
}

type request struct {
	url     string
	body    []byte
	headers [][2]string
}

// buildRequest is the SDK's request for the Messages stream call: URL, body (keys in the SDK's order) and headers.
func buildRequest(base, token string, google bool, wire Obj, timeout float64) (*request, error) {
	var vertex []string
	if google {
		vertex = vertexRe.FindStringSubmatch(base)
		if vertex == nil {
			return nil, &ValueError{base + " is not a Vertex AI address like https://aiplatform.googleapis.com/v1/projects/<project>/locations/global"}
		}
	}
	body := jsonx.NewObject()
	for _, k := range []string{"max_tokens", "messages", "model", "cache_control", "output_config", "system", "thinking", "tools", "tool_choice"} {
		if v, ok := wire.Get(k); ok {
			body.Set(k, v)
		}
	}
	body.Set("stream", true)
	r := &request{}
	ua := "Anthropic/Python " + SDKVersion
	root := base
	path := "/v1/messages"
	query := "beta=true"
	if vertex != nil {
		root = vertex[1]
		model, _ := body.Get("model")
		body.Delete("model")
		body.Set("anthropic_version", "vertex-2023-10-16")
		path = "/projects/" + vertex[2] + "/locations/" + vertex[3] + "/publishers/anthropic/models/" + pyStr(model) + ":streamRawPredict"
		query = ""
		ua = "AnthropicVertex/Python " + SDKVersion
	}
	u, err := url.Parse(root)
	if err != nil {
		return nil, &ValueError{err.Error()}
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = query
	r.url = u.String()
	s, err := jsonx.Marshal(body, jsonx.Compact)
	if err != nil {
		return nil, err
	}
	r.body = []byte(s)
	h := func(k, v string) { r.headers = append(r.headers, [2]string{k, v}) }
	h("Accept", "application/json")
	h("Content-Type", "application/json")
	h("User-Agent", ua)
	h("Accept-Encoding", "gzip, deflate")
	h("Connection", "keep-alive")
	h("X-Stainless-Lang", "python")
	h("X-Stainless-Package-Version", SDKVersion)
	h("X-Stainless-OS", stainlessOS())
	h("X-Stainless-Arch", stainlessArch())
	h("X-Stainless-Runtime", "CPython")
	h("X-Stainless-Runtime-Version", PythonVersion)
	h("X-Stainless-Async", "false")
	h("x-stainless-timeout", "NOT_GIVEN")
	h("x-stainless-retry-count", "0")
	h("x-stainless-read-timeout", jsonx.FloatRepr(timeout, false))
	h("x-stainless-helper-method", "stream")
	h("x-stainless-stream-helper", "beta.messages")
	if vertex != nil {
		h("Authorization", "Bearer "+token)
	} else {
		h("X-Api-Key", token)
		h("anthropic-version", "2023-06-01")
	}
	return r, nil
}

type stallWatch struct {
	limit time.Duration
	last  atomic.Int64
	fired atomic.Bool
	done  chan struct{}
	once  sync.Once
	cut   func()
}

func (w *stallWatch) data() { w.last.Store(time.Now().UnixNano()) }

func (w *stallWatch) start() {
	w.data()
	go func() {
		for {
			left := time.Duration(w.last.Load()) + w.limit - time.Duration(time.Now().UnixNano())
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
			w.cut()
			return
		}
	}()
}

func (w *stallWatch) stop() { w.once.Do(func() { close(w.done) }) }

func (w *stallWatch) err() error {
	return &StreamStalled{"only keep-alives and no reply data for " + strconv.FormatFloat(w.limit.Seconds(), 'g', 6, 64) + " s"}
}

// Send makes one model call and returns the normalized response (Python Anthropic.send).
func (p Provider) Send(a Agent, token, kind string) (Obj, error) {
	cfg := a.Cfg()
	if token == "" {
		env := KeyEnv(cfg, APIBase, APIKeyEnv)
		need := "name the variable that holds the key for this address (\"api_key_env\")"
		if env != "" {
			need = "set " + env
		}
		return nil, &HTTPStatusError{Status: 401, Body: dumps(jsonx.Obj("error", jsonx.Obj("type", "authentication_error", "message", need)))}
	}
	base := APIBase
	if v := get(cfg, "api_base"); truthy(v) {
		base = pyStr(v)
	}
	timeout := ResponseTimeout(cfg)
	google := isStr(get(cfg, "auth"), "google")
	if google && vertexRe.FindStringSubmatch(base) == nil {
		return nil, &ValueError{base + " is not a Vertex AI address like https://aiplatform.googleapis.com/v1/projects/<project>/locations/global"}
	}
	params := p.Params(a)
	msgs := params.Get
	messages, _ := msgs("messages")
	ml := messages.([]any)
	points := CachePoints(a.RequestEnds(), ml)
	a.Sending(params, "messages", points)
	wire := params
	if len(points) > 0 {
		wire = with(params, "messages", MarkCachePoints(ml, points))
	}
	rq, err := buildRequest(base, token, google, wire, timeout)
	if err != nil {
		return nil, err
	}

	if id, ok := get(cfg, "manager_session_id").(string); ok && truthy(get(cfg, "manager")) {
		rq.headers = append(rq.headers, [2]string{"X-Session-ID", id})
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SetAbort(cancel)
	defer a.SetAbort(nil)
	var timedOut atomic.Bool
	d := time.Duration(timeout * float64(time.Second))
	timer := time.AfterFunc(d, func() { timedOut.Store(true); cancel() })
	defer timer.Stop()

	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: d}).DialContext,
		TLSHandshakeTimeout:   d,
		DisableCompression:    true,
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
		ResponseHeaderTimeout: 0,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rq.url, bytes.NewReader(rq.body))
	if err != nil {
		return nil, err
	}
	for _, h := range rq.headers {
		req.Header[h[0]] = []string{h[1]}
	}
	// net/http writes Host and Content-Length itself; Connection and Accept-Encoding come from the map above.
	resp, err := client.Do(req)
	if err != nil {
		timer.Stop()
		if cerr := a.CheckCancel(); cerr != nil {
			return nil, cerr
		}
		if timedOut.Load() || isTimeout(err) {
			return nil, &TimeoutError{"the Anthropic API timed out"}
		}
		cause := ""
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		cause = " (" + err.Error() + ")"
		return nil, &ConnectionError{"Anthropic API connection failed: Connection error." + cause}
	}
	defer resp.Body.Close()
	timer.Stop()

	body, derr := bodyReader(resp)
	if derr != nil {
		return nil, derr
	}
	rd := &idleReader{io.LimitReader(body, 16<<20), timer, d}
	ra := retryAfter(resp.Header)
	fail := func(err error) (Obj, error) {
		if cerr := a.CheckCancel(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, err := io.ReadAll(rd)
		if err != nil && len(raw) == 0 && timedOut.Load() {
			return fail(&TimeoutError{"The read operation timed out"})
		}
		return fail(&HTTPStatusError{Status: resp.StatusCode, Body: httpErrorBody(resp.StatusCode, decodeReplace(raw)), RetryAfter: ra})
	}
	a.ResponseStarted()

	watch := &stallWatch{limit: time.Duration(timeout * KeepAliveGrace * float64(time.Second)), done: make(chan struct{}), cut: cancel}
	watch.start()
	defer watch.stop()

	st := &accumulator{bufs: map[int64]string{}}
	kinds := map[int64]string{}
	dec := newSSE(rd)
	var runErr error
loop:
	for {
		ev, err := dec.next()
		if err != nil {
			if err != io.EOF {
				runErr = err
			}
			break
		}
		if ev.event == "ping" || ev.event == "" {
			continue
		}
		if ev.event == "error" {
			runErr = &HTTPStatusError{Status: resp.StatusCode, Body: sseErrorBody(resp.StatusCode, ev.data), RetryAfter: ra}
			break
		}
		if ev.data == "" {
			continue
		}
		v, err := jsonx.Unmarshal(ev.data)
		if err != nil {
			runErr = err
			break
		}
		data, ok := asObj(v)
		if !ok {
			runErr = &decodeError{"unexpected stream event"}
			break
		}
		extra, err := st.accumulate(data)
		if err != nil {
			runErr = err
			break
		}
		for _, raw := range append([]Obj{data}, extra...) {
			watch.data()
			if raw != data {
				if cerr := a.CheckCancel(); cerr != nil {
					runErr = cerr
					break loop
				}
				continue
			}
			if err := relay(a, data, kinds); err != nil {
				runErr = err
				break loop
			}
		}
	}
	watch.stop()
	if runErr != nil {
		var hs *HTTPStatusError
		if watch.fired.Load() && !errors.As(runErr, &hs) {
			return fail(watch.err())
		}
		if timedOut.Load() {
			return fail(&TimeoutError{"The read operation timed out"})
		}
		if errors.Is(runErr, context.Canceled) {
			return fail(runErr)
		}
		return fail(runErr)
	}
	if watch.fired.Load() {
		return fail(watch.err())
	}
	if st.snap == nil {
		return fail(&decodeError{"stream ended without producing a Message with role=assistant"})
	}
	msg, err := st.final()
	if err != nil {
		return fail(err)
	}
	stop := get(msg, "stop_reason")
	if !truthy(stop) {
		if cerr := a.CheckCancel(); cerr != nil {
			return nil, cerr
		}
		return nil, &StreamInterrupted{"the stream ended before message_stop (no stop_reason)"}
	}
	a.SetRequestEnds(appendLast3(a.RequestEnds(), len(ml)))
	u := get(msg, "usage")
	num := func(k string) int64 { n, _ := toInt(get(u, k)); return n }
	read, written := num("cache_read_input_tokens"), num("cache_creation_input_tokens")
	stopS, _ := stop.(string)
	details := jsonx.Obj("reason", stop)
	if sd := get(msg, "stop_details"); truthy(sd) {
		details.Set("stop_details", sd)
	}
	incomplete := stopS == "max_tokens" || stopS == "model_context_window_exceeded"
	status := "completed"
	if incomplete {
		status = "incomplete"
	}
	var incDetails any
	if stopS == "max_tokens" || stopS == "refusal" || stopS == "model_context_window_exceeded" {
		incDetails = details
	}
	var refusal any
	if stopS == "refusal" {
		refusal = jsonx.Obj("type", "refusal")
		if sd := get(msg, "stop_details"); truthy(sd) {
			refusal = sd
		}
	}
	content := getOr(msg, "content", []any{})
	if !truthy(content) {
		content = []any{}
	}
	reply := jsonx.Obj(
		"output", content,
		"model", get(msg, "model"),
		"stop_reason", stop,
		"status", status,
		"incomplete_details", incDetails,
		"refusal", refusal,
		"input_transformations", get(msg, "input_transformations"),
		"usage", jsonx.Obj(
			"input_tokens", num("input_tokens")+read+written,
			"input_tokens_details", jsonx.Obj("cached_tokens", read, "cache_write_tokens", written),
			"output_tokens", num("output_tokens"),
			"output_tokens_details", jsonx.Obj("reasoning_tokens", int64(0))))
	if _, managed := cfg.Get("manager"); managed && get(u, "cache_read_input_tokens") != nil {
		reply.Set("_manager_cached", read)
	}
	return reply, nil
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func appendLast3(ends []int, n int) []int {
	out := append(append([]int(nil), ends...), n)
	if len(out) > 3 {
		out = out[len(out)-3:]
	}
	return out
}

// relay passes streamed events on in the Responses event names the display understands.
func relay(a Agent, e Obj, kinds map[int64]string) error {
	t, _ := get(e, "type").(string)
	idx, _ := toInt(get(e, "index"))
	switch t {
	case "content_block_start":
		bt, _ := get(get(e, "content_block"), "type").(string)
		kinds[idx] = bt
		if bt == "thinking" {
			a.OnStream("response.reasoning_summary_part.added", jsonx.NewObject())
		}
		return nil
	case "content_block_delta":
		d := get(e, "delta")
		switch get(d, "type") {
		case "text_delta":
			a.OnStream("response.output_text.delta", jsonx.Obj("delta", get(d, "text")))
			return nil
		case "thinking_delta":
			a.OnStream("response.reasoning_summary_text.delta", jsonx.Obj("delta", get(d, "thinking")))
			return nil
		}
	case "content_block_stop":
		if kinds[idx] == "thinking" {
			a.OnStream("response.reasoning_summary_part.done", jsonx.NewObject())
		} else {
			a.OnStream("response.output_item.done", jsonx.NewObject())
		}
		return nil
	case "message_stop":
		a.OnStream("response.completed", jsonx.NewObject())
		return nil
	}
	return a.CheckCancel()
}
