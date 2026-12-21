package chat

import (
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func dump(t *testing.T, v any) string {
	t.Helper()
	s, err := jsonx.Dumps(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func errKind(err error) string {
	var sf *StreamFailure
	var si *StreamInterrupted
	switch {
	case errors.As(err, &sf):
		return "StreamFailure"
	case errors.As(err, &si):
		return "StreamInterrupted"
	}
	return "Exception"
}

func streamBytes(t *testing.T, arg any) []byte {
	o := arg.(*Object)
	if h, ok := o.Get("hex"); ok {
		b, err := hex.DecodeString(h.(string))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	s, _ := o.Get("text")
	return []byte(s.(string))
}

func eventsOf(a *SimpleAgent) []any {
	out := []any{}
	for _, e := range a.Events {
		out = append(out, []any{e.Kind, e.Data})
	}
	return out
}

func asObj(v any) *Object { return v.(*Object) }

func sameJSON(t *testing.T, c golden.Case, got, want any) {
	t.Helper()
	g, w := dump(t, got), dump(t, want)
	if g != w {
		t.Errorf("%s/%s:\n got  %.600s\n want %.600s", c.Fn, c.Name, g, w)
	}
}

func fl(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestGolden(t *testing.T) {
	cases := golden.Load(t, "chat")
	if len(cases) < 5000 {
		t.Fatalf("only %d chat vectors", len(cases))
	}
	ch := Chat{}
	counts := map[string]int{}
	for _, c := range cases {
		counts[c.Fn]++
		a := c.Args
		switch c.Fn {
		case "effort":
			sameJSON(t, c, Effort(a[0], a[1].(string), a[2].(string)), c.Want)
		case "target":
			host, raw, slug, err := Target(a[0], a[1])
			if w, ok := c.Want.(*Object); ok {
				if _, isErr := w.Get("error"); isErr && err == nil {
					t.Errorf("%s: expected error", c.Name)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", c.Name, err)
				continue
			}
			sameJSON(t, c, []any{host, raw, slug}, c.Want)
		case "sends_reasoning":
			s, f := SendsReasoning(a[0], a[1].(string), a[2].(string), a[3].([]any))
			sameJSON(t, c, []any{s, f}, c.Want)
		case "mistral_ids":
			m := map[string]string{}
			out := []any{}
			for _, x := range a[0].([]any) {
				out = append(out, MistralID(x, m))
			}
			sameJSON(t, c, out, c.Want)
		case "merge_stream_list":
			sameJSON(t, c, MergeStreamList(a[0].([]any), a[1]), c.Want)
		case "mark_cache":
			sameJSON(t, c, MarkAnthropicCache(a[0].([]any)), c.Want)
		case "deployment":
			sameJSON(t, c, Deployment(a[0], a[1]), c.Want)
		case "body":
			cfg := asObj(a[0])
			sa := &SimpleAgent{PromptText: "sys"}
			sa.Config, _ = orElse(getAny(cfg, "cfg"), jsonx.NewObject()).(*Object)
			if v, ok := cfg.Get("prompt"); ok {
				sa.PromptText = v.(string)
			}
			sa.ToolSpecs, _ = getAny(cfg, "tools").([]any)
			sa.Transcript, _ = getAny(cfg, "items").([]any)
			sa.NoStreamOpt = truthy(getAny(cfg, "no_stream_options"))
			before := dump(t, sa.Transcript)
			body, err := ch.Body(sa)
			if w, ok := c.Want.(*Object); ok && hasKey(w, "error") && w.Len() == 1 {
				if err == nil {
					t.Errorf("%s: expected an error", c.Name)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", c.Name, err)
				continue
			}
			sameJSON(t, c, body, c.Want)
			if dump(t, sa.Transcript) != before {
				t.Errorf("%s: body mutated the transcript", c.Name)
			}
		case "normalize_parts":
			sameJSON(t, c, ch.NormalizeParts(a[0].([]any)), c.Want)
		case "user":
			sameJSON(t, c, ch.User(a[0].([]any)), c.Want)
		case "note":
			sameJSON(t, c, ch.Note(a[0].(string)), c.Want)
		case "tool_result":
			sameJSON(t, c, ch.ToolResult(a[0], a[1].(string)), c.Want)
		case "open_calls":
			sameJSON(t, c, ch.OpenCalls(a[0].([]any)), c.Want)
		case "pair_calls":
			items, n := ch.PairCalls(a[0].([]any), a[1].(string))
			sameJSON(t, c, obj("items", items, "added", int64(n)), c.Want)
		case "strip_images":
			items := a[0].([]any)
			n := ch.StripImages(items)
			sameJSON(t, c, obj("items", items, "removed", int64(n)), c.Want)
		case "strip_reasoning":
			items := a[0].([]any)
			n := ch.StripReasoning(items)
			sameJSON(t, c, obj("items", items, "removed", int64(n)), c.Want)
		case "tools":
			sameJSON(t, c, ch.Tools(a[0].([]any)), c.Want)
		case "digest":
			items, calls, text := ch.Digest(a[0].(*Object), a[1].(bool))
			cl := []any{}
			for _, x := range calls {
				cl = append(cl, x)
			}
			sameJSON(t, c, []any{items, cl, text}, c.Want)
		case "usage":
			sameJSON(t, c, ch.Usage(asObj(a[0])), c.Want)
		case "from_json":
			sameJSON(t, c, ch.FromJSON(asObj(a[0])), c.Want)
		case "json_reply":
			d, err := CheckJSONReply(a[0], CompleteReply)
			w := asObj(c.Want)
			if err != nil {
				if k, _ := getAny(w, "error").(string); k != errKind(err) {
					t.Errorf("%s: error %v, want %s", c.Name, err, dump(t, w))
				} else if k != "Exception" {
					if msg := getAny(w, "msg"); msg != err.Error() {
						t.Errorf("%s: message %q want %q", c.Name, err.Error(), msg)
					}
				}
				continue
			}
			sameJSON(t, c, obj("ok", ch.FromJSON(d)), w)
		case "responses_parts":
			sameJSON(t, c, ResponsesParts(a[0].([]any)), c.Want)
		case "responses_to_chat":
			sameJSON(t, c, ResponsesToChat(a[0].([]any)), c.Want)
		case "chat_to_responses":
			sameJSON(t, c, ChatToResponses(a[0].([]any)), c.Want)
		case "iter_sse":
			got := []any{}
			err := IterSSE(strings.NewReader(string(streamBytes(t, a[0]))), func(e SSEEvent) bool {
				var ev any
				if e.HasEvent {
					ev = e.Event
				}
				got = append(got, []any{ev, e.Data})
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, c, got, c.Want)
		case "read_stream":
			sa := &SimpleAgent{}
			out, err := ch.ReadStream(strings.NewReader(string(streamBytes(t, a[0]))), sa)
			w := asObj(c.Want)
			if k, isErr := getAny(w, "error").(string); isErr {
				if err == nil {
					t.Errorf("%s: expected %s", c.Name, k)
					continue
				}
				if errKind(err) != k {
					t.Errorf("%s: error %v, want %s", c.Name, err, dump(t, w))
					continue
				}
				if k == "Exception" {
					continue
				}
				got := obj("error", k, "msg", err.Error())
				if sf, ok := err.(*StreamFailure); ok {
					got.Set("code", sf.Code)
					got.Set("retry_after", fl(sf.RetryAfter))
				}
				got.Set("events", eventsOf(sa))
				sameJSON(t, c, got, w)
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", c.Name, err)
				continue
			}
			sameJSON(t, c, obj("out", out, "events", eventsOf(sa)), w)
		case "stream_failure":
			var ra *float64
			if f, ok := a[2].(float64); ok {
				ra = &f
			}
			e := NewStreamFailure(a[0], a[1].(string), ra)
			sameJSON(t, c, obj("msg", e.Error(), "code", e.Code, "retry_after", fl(e.RetryAfter)), c.Want)
		case "retry_after":
			h := http.Header{}
			h.Set("Retry-After", a[0].(string))
			sameJSON(t, c, fl(RetryAfter(h)), c.Want)
		default:
			t.Fatalf("unknown vector fn %q", c.Fn)
		}
	}
	t.Logf("%d vectors: %v", len(cases), counts)
}
