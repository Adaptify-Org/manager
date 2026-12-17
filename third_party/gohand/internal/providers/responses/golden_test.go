package responses

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

func dumps(t *testing.T, v any) string {
	t.Helper()
	s, err := jsonx.Dumps(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func b64(t *testing.T, v any) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(v.(string))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func lineIter(t *testing.T, v any) common.LineIter {
	var lines [][]byte
	for _, l := range v.([]any) {
		lines = append(lines, b64(t, l))
	}
	i := 0
	return func() ([]byte, error) {
		if i >= len(lines) {
			return nil, errEOF
		}
		i++
		return lines[i-1], nil
	}
}

var errEOF = errors.New("EOF")

func init() { errEOF = ioEOF() }

// errDesc describes an error like the generator's _exc.
func errDesc(err error) *jsonx.Object {
	o := jsonx.NewObject()
	switch e := err.(type) {
	case *common.StreamFailure:
		o.Set("type", "StreamFailure").Set("msg", e.Error()).Set("code", e.Code).Set("body", e.Body)
		if e.RetryAfter != nil {
			o.Set("retry_after", *e.RetryAfter)
		} else {
			o.Set("retry_after", nil)
		}
	case *common.StreamInterrupted:
		o.Set("type", "StreamInterrupted").Set("msg", e.Error())
	default:
		name, _, _ := strings.Cut(err.Error(), ":")
		o.Set("type", name)
	}
	return o
}

// sameErr compares an error description with the golden one (full detail for the stream errors, type for others).
func sameErr(t *testing.T, name string, got, want *jsonx.Object) {
	t.Helper()
	gt, _ := got.Get("type")
	wt, _ := want.Get("type")
	if gt != wt {
		t.Errorf("%s: error type %v want %v (%v)", name, gt, wt, got)
		return
	}
	if gt == "StreamFailure" || gt == "StreamInterrupted" {
		for _, k := range []string{"msg", "code", "body", "retry_after"} {
			g, _ := got.Get(k)
			w, _ := want.Get(k)
			if dumps(t, g) != dumps(t, w) {
				t.Errorf("%s: %s = %s want %s", name, k, dumps(t, g), dumps(t, w))
			}
		}
	}
}

func fptr(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func TestGolden(t *testing.T) {
	R := Responses{}
	counts := map[string]int{}
	for _, c := range golden.Load(t, "providers_responses") {
		counts[c.Fn]++
		name := c.Fn + "/" + c.Name
		check := func(got any) {
			t.Helper()
			if g, w := dumps(t, got), dumps(t, c.Want); g != w {
				t.Errorf("%s:\n got %s\nwant %s", name, g, w)
			}
		}
		switch c.Fn {
		case "decode_replace":
			check(common.DecodeReplace(b64(t, c.Args[0])))
		case "iter_sse":
			got := []any{}
			err := common.IterSSE(lineIter(t, c.Args[0]), func(e *string, d string) (bool, error) {
				var ev any
				if e != nil {
					ev = *e
				}
				got = append(got, []any{ev, d})
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			check(got)
		case "read_stream":
			want := golden.Obj(c.Want)
			events := []any{}
			resp, err := common.ReadStream(lineIter(t, c.Args[0]), func(k string, d *jsonx.Object) { events = append(events, []any{k, d}) })
			if w, ok := want.Get("ok"); ok {
				if err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				if dumps(t, resp) != dumps(t, w) {
					t.Errorf("%s:\n got %s\nwant %s", name, dumps(t, resp), dumps(t, w))
				}
			} else {
				if err == nil {
					t.Errorf("%s: want an error", name)
					continue
				}
				we, _ := want.Get("error")
				sameErr(t, name, errDesc(err), we.(*jsonx.Object))
			}
			if c.Name != "listener_nonstring_type" {
				we, _ := want.Get("events")
				if dumps(t, events) != dumps(t, we) {
					t.Errorf("%s events:\n got %s\nwant %s", name, dumps(t, events), dumps(t, we))
				}
			}
		case "check_json_reply":
			want := golden.Obj(c.Want)
			d, err := common.CheckJSONReply(c.Args[0], func(d *jsonx.Object) bool {
				st := common.Get(d, "status")
				o, has := d.Get("output")
				_, isList := o.([]any)
				return (st == "completed" || st == "incomplete") && (!has || isList)
			})
			if w, ok := want.Get("ok"); ok {
				if err != nil {
					t.Errorf("%s: %v", name, err)
				} else if dumps(t, d) != dumps(t, w) {
					t.Errorf("%s: got %s", name, dumps(t, d))
				}
			} else if err == nil {
				t.Errorf("%s: want an error", name)
			} else {
				we, _ := want.Get("error")
				sameErr(t, name, errDesc(err), we.(*jsonx.Object))
			}
		case "stream_failure":
			var ra *float64
			if f, ok := c.Args[2].(float64); ok {
				ra = &f
			}
			e := common.NewStreamFailure(c.Args[0], c.Args[1].(string), ra)
			check(jsonx.Obj("msg", e.Error(), "retry_after", fptr(e.RetryAfter)))
		case "retry_after":
			h := map[string]string{}
			golden.Obj(c.Args[0]).Each(func(k string, v any) bool { h[k] = v.(string); return true })
			check(fptr(common.RetryAfterMap(h)))
		case "timeouts":
			a, err1 := common.ResponseTimeout(golden.Obj(c.Args[0]))
			b, err2 := common.StallTimeout(golden.Obj(c.Args[0]))
			if err1 != nil || err2 != nil {
				check(jsonx.Obj("error", true))
			} else {
				check([]any{a, b})
			}
		case "image_mime":
			check(common.ImageMime(b64(t, c.Args[0])))
		case "data_url":
			if m, d, ok := common.DataURL(c.Args[0].(string)); ok {
				check([]any{m, d})
			} else {
				check(nil)
			}
		case "text":
			check(common.Text(c.Args[0]))
		case "deployment":
			check(common.Deployment(c.Args[0], c.Args[1]))
		case "user":
			check(R.User(c.Args[0].([]any)))
		case "note":
			check(R.Note(c.Args[0].(string)))
		case "tool_result":
			check(R.ToolResult(c.Args[0], c.Args[1].(string)))
		case "pair_calls":
			items := c.Args[0].([]any)
			n := R.PairCalls(&items, c.Args[1].(string))
			check(jsonx.Obj("items", items, "n", n))
		case "open_calls":
			check(R.OpenCalls(c.Args[0].([]any)))
		case "digest":
			kept, calls, text := R.Digest(common.Obj(c.Args[0]), c.Args[1].(bool))
			check(jsonx.Obj("kept", kept, "calls", calls, "text", text))
		case "strip_images":
			items := c.Args[0].([]any)
			n := R.StripImages(items)
			check(jsonx.Obj("items", items, "n", n))
		case "strip_reasoning":
			items := c.Args[0].([]any)
			n := R.StripReasoning(&items)
			check(jsonx.Obj("items", items, "n", n))
		case "sendable":
			check(R.Sendable(c.Args[0].([]any)))
		case "body":
			a := newAgent(golden.Obj(c.Args[0]))
			a.items = c.Args[1].([]any)
			b, err := R.Body(a, c.Args[2].(bool))
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			want := golden.Obj(c.Want)
			w, _ := want.Get("text")
			if got := dumps(t, b); got != w.(string) {
				t.Errorf("%s:\n got %s\nwant %s", name, got, w)
			}
		case "steerable":
			a := newAgent(golden.Obj(c.Args[0]))
			a.steerable, a.wsOff = c.Args[1].(bool), c.Args[2].(bool)
			check(R.Steerable(a))
		default:
			t.Errorf("unknown golden fn %q", c.Fn)
		}
	}
	t.Logf("golden cases: %v", counts)
}
