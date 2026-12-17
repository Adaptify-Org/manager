package loop

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

func enc(v any) string { return jsonx.MustMarshal(v, jsonx.Default) }

func testAgent(t *testing.T, cfg *jsonx.Object, meta *jsonx.Object) *Agent {
	t.Helper()
	a, err := NewAgent(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.LogToStderr, a.Stderr = false, io.Discard
	c := DefaultConfig()
	if cfg != nil {
		cfg.Each(func(k string, v any) bool { c.Set(k, v); return true })
	}
	a.cfg = c
	if meta != nil {
		meta.Each(func(k string, v any) bool { a.meta.Set(k, v); return true })
	}
	return a
}

func nilOr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func mkNet(kind, msg string) error {
	n := &netError{msg: msg}
	reason := msg
	switch kind {
	case "StreamInterrupted":
		return &common.StreamInterrupted{Msg: msg}
	case "StreamStalled":
		return &common.StreamStalled{Msg: msg}
	case "TimeoutError":
		n.timeout, n.pyName = true, "TimeoutError"
	case "URLError(refused)":
		reason = "[Errno ECONNREFUSED] " + msg
		n.urlError, n.refused, n.connection, n.pyName = true, true, true, "ConnectionRefusedError"
	case "URLError(gai)":
		reason = "[Errno 8] " + msg
		n.urlError, n.gai, n.connection, n.pyName = true, true, true, "gaierror"
	case "URLError(timeout)":
		n.urlError, n.timeout, n.pyName = true, true, "TimeoutError"
	case "URLError(other)":
		n.urlError, n.pyName = true, "str"
	case "URLError(netunreach)":
		reason = "[Errno ENETUNREACH] " + msg
		n.urlError, n.netErrno, n.pyName = true, true, "OSError"
	case "URLError(reset)":
		n.urlError, n.connection, n.pyName = true, true, "ConnectionResetError"
	case "ConnectionResetError":
		n.connection, n.pyName = true, "ConnectionResetError"
	case "ConnectionRefusedError":
		n.msg = "[Errno ECONNREFUSED] " + msg
		n.connection, n.refused, n.pyName = true, true, "ConnectionRefusedError"
	case "HTTPException":
		n.httpExc, n.pyName = true, "HTTPException"
	case "IncompleteRead":
		n.msg = "IncompleteRead(2 bytes read)"
		n.httpExc, n.pyName = true, "IncompleteRead"
	case "SSLError":
		n.msg = "('" + msg + "',)"
		n.ssl, n.pyName = true, "SSLError"
	case "SSLCertVerificationError":
		n.msg = "('" + msg + "',)"
		n.ssl, n.sslVerify, n.pyName = true, true, "SSLCertVerificationError"
	case "OSError":
		n.pyName = "OSError"
	case "OSError(enetdown)":
		n.msg = "[Errno ENETDOWN] " + msg
		n.netErrno, n.pyName = true, "OSError"
	default:
		panic(kind)
	}
	if n.urlError {
		n.reason = reason
		n.msg = "<urlopen error " + reason + ">"
	}
	return n
}

func TestGolden(t *testing.T) {
	cases := golden.Load(t, "loop")
	counts := map[string]int{}
	for _, c := range cases {
		var got any
		a := c.Args
		switch c.Fn {
		case "default_config":
			got = DefaultConfig()
		case "pricing":
			rows := []any{}
			for _, r := range pricingRows {
				rows = append(rows, []any{r.name, r.rate})
			}
			got = rows
		case "tool_specs":
			got = ToolSpecs(a[0].(string))
		case "base_model":
			got = BaseModel(a[0])
		case "account":
			cfg := golden.Obj(a[0])
			ag := testAgent(t, cfg, nil)
			ag.meta.Set("turn", int64(3))
			seven := int64(7)
			ag.req = &seven
			resp := jsonx.Obj("usage", a[1], "status", "completed", "model", "m", "_latency_s", a[2])
			ag.account(resp)
			raw, _ := os.ReadFile(filepath.Join(ag.logDir, "journal.jsonl"))
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			j := jsonx.MustUnmarshal(lines[len(lines)-1]).(*jsonx.Object)
			j.Delete("ts")
			meta := copyObj(ag.meta)
			for _, k := range []string{"t0", "session_id", "src_hash"} {
				meta.Delete(k)
			}
			got = jsonx.Obj("meta", meta, "cost_usd_journal", get(j, "cost_usd"), "journal", j)
		case "cached_pricing":
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(enc(a[0])), 0o666); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FREEHAND_HOME", dir)
			ag := testAgent(t, jsonx.Obj("model", a[1]), nil)
			ag.account(jsonx.Obj("usage", jsonx.Obj("input_tokens", int64(1000), "output_tokens", int64(100)), "status", "completed"))
			got = jsonx.Obj("cost_known", get(ag.meta, "cost_known"), "cost_usd", get(ag.meta, "cost_usd"))
		case "invalid_arguments":
			got = nilOr(InvalidArguments(a[0], a[1]))
		case "text_size":
			n, i := TextSize(a[0])
			got = []any{n, i}
		case "estimate_tokens":
			est, ok, bi, ai := EstimateTokens(a[0].(int64), a[1].([]any), a[2].([]any))
			var e any
			if ok {
				e = est
			}
			got = []any{e, bi, ai}
		case "viewed_images":
			if v := ViewedImages(a[0].([]any), a[1].([]any)); v != nil {
				got = v
			}
		case "image_size":
			got = ImageSize(a[0].(string))
		case "image_payload":
			got = ImagePayload(golden.Obj(a[0]))
		case "image_part":
			raw, _ := hex.DecodeString(a[0].(string))
			if p := ImagePart(raw); p != nil {
				got = p
			}
		case "strip_image_parts":
			items := a[0].([]any)
			n := StripImageParts(items)
			got = []any{items, int64(n)}
		case "strip_reasoning_items":
			items, n := StripReasoningItems(a[0].([]any))
			got = []any{items, int64(n)}
		case "error_detail":
			got = ErrorDetail(a[0].(string))
		case "model_error":
			e := NewModelError(int(a[0].(int64)), a[1].(string))
			got = jsonx.Obj("str", e.Error(), "code", nilOr(e.Code), "rejects", e.RejectsTranscriptEdit(),
				"overflow", overflow(e.Status, e.Code, e.Body), "image_input", ImageInputError(e.Body))
		case "retry_delay":
			got = retryDelayAt(int(a[0].(int64)), toF(a[1]))
		case "failure_text":
			ag := testAgent(t, golden.Obj(a[0]), jsonx.Obj("auth", a[1]))
			e := NewModelError(int(a[2].(int64)), a[3].(string))
			e.RetriedS = toF(a[4])
			got = ag.FailureText(e)
		case "status_line":
			meta, cfg := golden.Obj(a[0]), golden.Obj(a[1])
			ag := testAgent(t, cfg, meta)
			nowFn = func() float64 { return 1000.0 + toF(a[2]) }
			got = ag.StatusLine()
			nowFn = realNow
		case "net":
			if a[0] == nil {
				got = jsonx.Obj("problem", connectionProblem(nil, false), "connection_failure", false, "network_error", false, "str", "")
				break
			}
			err := mkNet(a[0].(string), a[1].(string))
			n := classify(err, false)
			cf, ne := false, false
			if n != nil {
				cf, ne = n.connectionFailure(), n.networkError()
			}
			want := golden.Obj(c.Want)
			got = jsonx.Obj("problem", connectionProblem(err, false), "connection_failure", cf, "network_error", ne, "str", get(want, "str"))
		case "refused_here":
			got = refusedHere(mkNet(a[0].(string), a[1].(string)), a[2])
		case "plan_signs":
			t.Setenv("FREEHAND_HOME", t.TempDir())
			got = planSigns(mergeCfg(golden.Obj(a[0])))
		case "key_env":
			p, err := GetProvider(a[1])
			if err != nil {
				t.Fatal(err)
			}
			got = nilOr(KeyEnv(golden.Obj(a[0]), p))
		case "to_responses":
			got = AnthropicToResponses(a[0].([]any))
		case "to_anthropic":
			got = ToAnthropic(a[0].([]any))
		case "anthropic_id":
			mp := map[string]string{}
			ids := []any{}
			for _, raw := range a[0].([]any) {
				ids = append(ids, anthropicID(raw, mp))
			}
			m := jsonx.NewObject()
			keys := make([]string, 0, len(mp))
			for k := range mp {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				m.Set(k, mp[k])
			}
			got = jsonx.Obj("ids", ids, "map", m)
		case "convert":
			r, ok := Convert(a[0].([]any), a[1].(string), a[2].(string))
			if ok {
				got = r
			}
		default:
			t.Fatalf("unknown fn %q", c.Fn)
		}
		counts[c.Fn]++
		if g, w := enc(got), enc(c.Want); g != w {
			t.Errorf("%s %s:\n got %.400s\nwant %.400s", c.Fn, c.Name, g, w)
			counts["_fail"]++
			if counts["_fail"] > 12 {
				t.Fatal("too many failures")
			}
		}
	}
	t.Log(fmt.Sprint(counts))
}

var realNow = nowFn

func mergeCfg(o *jsonx.Object) *jsonx.Object {
	c := DefaultConfig()
	o.Each(func(k string, v any) bool { c.Set(k, v); return true })
	return c
}

func toF(v any) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	}
	panic(v)
}
