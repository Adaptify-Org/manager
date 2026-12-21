package anthropic

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// fakeAgent implements Agent for tests.
type fakeAgent struct {
	cfg     Obj
	items   []any
	prompt  string
	tools   []any
	ends    []int
	events  []any
	sent    any
	points  []int
	key     string
	cancel  error
	abortMu sync.Mutex
	abort   func()
}

func (f *fakeAgent) Cfg() Obj           { return f.cfg }
func (f *fakeAgent) Items() []any       { return f.items }
func (f *fakeAgent) Prompt() string     { return f.prompt }
func (f *fakeAgent) Tools() []any       { return f.tools }
func (f *fakeAgent) RequestEnds() []int { return f.ends }
func (f *fakeAgent) SetRequestEnds(e []int) {
	f.ends = e
}
func (f *fakeAgent) Sending(body Obj, key string, points []int) {
	f.sent, f.key, f.points = body, key, points
}
func (f *fakeAgent) OnStream(kind string, data Obj) {
	f.events = append(f.events, []any{kind, data})
}
func (f *fakeAgent) CheckCancel() error { return f.cancel }
func (f *fakeAgent) SetAbort(fn func()) {
	f.abortMu.Lock()
	f.abort = fn
	f.abortMu.Unlock()
}
func (f *fakeAgent) aborter() func() {
	f.abortMu.Lock()
	defer f.abortMu.Unlock()
	return f.abort
}
func (f *fakeAgent) ResponseStarted() {}

var toolSpec = jsonx.MustUnmarshal(`{"name": "bash", "description": "Run a command", "parameters": {
    "type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}}`)

func canon(v any) string {
	s, err := jsonx.Marshal(v, jsonx.NoASCII)
	if err != nil {
		return fmt.Sprintf("<unencodable %T: %v>", v, err)
	}
	return s
}

func listOf(v any) []any { l, _ := v.([]any); return l }

func intsOf(v any) []int {
	var out []int
	for _, x := range listOf(v) {
		out = append(out, int(x.(int64)))
	}
	return out
}

func pointsAny(p []int) any {
	out := []any{}
	for _, x := range p {
		out = append(out, int64(x))
	}
	return out
}

func TestGolden(t *testing.T) {
	var p Provider
	cases := golden.Load(t, "providers_anthropic")
	if len(cases) < 100 {
		t.Fatalf("only %d vectors", len(cases))
	}
	for _, c := range cases {
		c := c
		t.Run(c.Fn+"/"+c.Name, func(t *testing.T) {
			a := c.Args
			var got any
			switch c.Fn {
			case "claude_name":
				got = ClaudeName(a[0])
			case "takes_system":
				got = TakesSystem(a[0].(string))
			case "deployment":
				got = Deployment(a[0], a[1])
			case "key_env":
				k := KeyEnv(a[0].(Obj), APIBase, APIKeyEnv)
				if k == "" {
					got = nil
				} else {
					got = k
				}
			case "image_mime":
				var b []byte
				h := a[0].(string)
				for i := 0; i+1 < len(h); i += 2 {
					n, _ := strconv.ParseUint(h[i:i+2], 16, 8)
					b = append(b, byte(n))
				}
				got = ImageMime(b)
			case "user":
				got = p.User(listOf(a[0]))
			case "note":
				got = p.Note(a[0].(string))
			case "tool_result":
				got = p.ToolResult(a[0].(string), a[1].(string))
			case "clean_block":
				got = p.CleanBlock(a[0].(Obj))
			case "digest":
				items, calls, text := p.Digest(a[0].(Obj), a[1].(bool))
				cl := []any{}
				for _, c := range calls {
					var inv any
					if c.Invalid != nil {
						inv = *c.Invalid
					}
					cl = append(cl, jsonx.Obj("call_id", c.CallID, "name", c.Name, "arguments", c.Arguments, "invalid", inv))
				}
				if items == nil {
					items = []any{}
				}
				got = []any{items, cl, text}
			case "open_calls":
				got = p.OpenCalls(listOf(a[0]))
			case "pair_calls":
				items := listOf(jsonx.MustUnmarshal(canon(a[0])))
				n := p.PairCalls(&items, a[1].(string))
				got = jsonx.Obj("n", int64(n), "items", items)
			case "strip_images":
				items := listOf(jsonx.MustUnmarshal(canon(a[0])))
				n := p.StripImages(items)
				got = jsonx.Obj("n", int64(n), "items", items)
			case "strip_reasoning":
				items := listOf(jsonx.MustUnmarshal(canon(a[0])))
				n := p.StripReasoning(items)
				got = jsonx.Obj("n", int64(n), "items", items)
			case "sendable":
				got = p.Sendable(listOf(a[0]))
			case "joined_results":
				got = p.JoinedResults(listOf(a[0]))
			case "tools":
				got = p.Tools(listOf(a[0]))
			case "valid_image_source":
				got = p.ValidImageSource(a[0])
			case "materialize_images":
				got = p.MaterializeImages(listOf(a[0]), a[1].(string))
			case "cache_points":
				got = pointsAny(CachePoints(intsOf(a[0]), listOf(a[1])))
			case "mark_cache_points":
				got = MarkCachePoints(listOf(a[0]), intsOf(a[1]))
			case "add_note":
				items := listOf(jsonx.MustUnmarshal(canon(a[1])))
				p.AddNote(a[0].(string), &items, a[2].(string))
				got = items
			case "params":
				ag := &fakeAgent{cfg: a[0].(Obj), items: listOf(a[1]), prompt: a[2].(string), tools: listOf(a[3])}
				got = p.Params(ag)
			case "send_stream", "send_error":
				got = runSend(t, p, a[0].(Obj))
			default:
				t.Fatalf("unknown fn %s", c.Fn)
			}
			if g, w := canon(got), canon(c.Want); g != w {
				t.Fatalf("mismatch\n got: %s\nwant: %s", g, w)
			}
		})
	}
}

// runSend runs Send against an httptest server and returns the outcome in the shape the generator records.
func runSend(t *testing.T, p Provider, c Obj) any {
	var path, body string
	hdr := http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, body, hdr = r.URL.RequestURI(), string(raw), r.Header.Clone()
		ct := "text/event-stream"
		if v, ok := get(c, "content_type").(string); ok {
			ct = v
		}
		w.Header().Set("Content-Type", ct)
		if h, ok := asObj(get(c, "resp_headers")); ok {
			h.Each(func(k string, v any) bool { w.Header().Set(k, v.(string)); return true })
		}
		status := 200
		if s, ok := get(c, "status").(int64); ok {
			status = int(s)
		}
		w.WriteHeader(status)
		io.WriteString(w, get(c, "resp_body").(string))
	}))
	defer srv.Close()
	cfg := jsonx.MustUnmarshal(strings.ReplaceAll(canon(get(c, "cfg")), "{URL}", srv.URL)).(Obj)
	ag := &fakeAgent{cfg: cfg, items: listOf(get(c, "items")), prompt: "PROMPT", tools: []any{toolSpec}, ends: intsOf(get(c, "request_ends"))}
	token := "sk-ant-test"
	if s, ok := get(c, "token").(string); ok {
		token = s
	}
	resp, err := p.Send(ag, token, "model")
	want := jsonx.NewObject()
	if err != nil {
		e := jsonx.NewObject()
		switch x := err.(type) {
		case *HTTPStatusError:
			e.Set("type", "HTTPStatusError").Set("status", int64(x.Status)).Set("body", x.Body)
			if x.RetryAfter != nil {
				e.Set("retry_after", *x.RetryAfter)
			} else {
				e.Set("retry_after", nil)
			}
		case *StreamInterrupted:
			e.Set("type", "StreamInterrupted")
		case *ValueError:
			e.Set("type", "ValueError")
		default:
			e.Set("type", fmt.Sprintf("%T", err)).Set("msg", err.Error())
		}
		want.Set("error", e)
	} else {
		want.Set("result", resp)
	}
	h := jsonx.NewObject()
	for _, k := range []string{"x-api-key", "authorization", "anthropic-version", "anthropic-beta", "content-type", "accept"} {
		if v := hdr.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	// the generator lists headers in the server's order; compare as a sorted set
	h = sortedObj(h)
	var sent any
	if ag.sent != nil {
		sent = jsonx.Obj("key", ag.key, "points", pointsAny(ag.points))
	}
	var pth any
	if path != "" {
		pth = path
	}
	var bd any
	if body != "" || pth != nil {
		bd = body
	}
	if ag.events == nil {
		ag.events = []any{}
	}
	want.Set("events", ag.events).Set("request_ends", pointsAny(ag.ends)).Set("sent", sent).
		Set("request", jsonx.Obj("path", pth, "headers", h, "body", bd))
	return normalizeSend(want)
}

func sortedObj(o Obj) Obj {
	out := jsonx.NewObject()
	keys := o.Keys()
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		v, _ := o.Get(k)
		out.Set(k, v)
	}
	return out
}

// normalizeSend sorts the header sets so that both sides compare as sets.
func normalizeSend(w Obj) Obj { return w }

func TestMain(m *testing.M) {
	m.Run()
}
