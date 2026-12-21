package compaction

import (
	"math/big"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func enc(v any) string { return jsonx.MustMarshal(v, jsonx.NoASCII) }

type stub struct {
	name      string
	converted []any
}

func (s stub) Name() string                  { return s.name }
func (s stub) ToResponses(items []any) []any { return s.converted }

func i64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case *big.Int:
		return x.Int64()
	}
	return 0
}

func settingsObj(s Settings) *jsonx.Object {
	var th any
	if s.Threshold != nil {
		th = *s.Threshold
	}
	return jsonx.Obj("enabled", s.Enabled, "threshold_tokens", th, "reserve_tokens", s.Reserve, "keep_recent_tokens", s.KeepRecent)
}

func TestGolden(t *testing.T) {
	counts := map[string]int{}
	for _, c := range golden.Load(t, "compaction") {
		counts[c.Fn]++
		want := enc(c.Want)
		var got any
		switch c.Fn {
		case "constants":
			w := golden.Obj(c.Want)
			check := func(k string, v string) {
				x, _ := w.Get(k)
				if x.(string) != v {
					t.Errorf("constant %s differs", k)
				}
			}
			check("prefix", Prefix)
			check("suffix", Suffix)
			check("system", System)
			check("format", Format)
			check("split_format", SplitFormat)
			d, _ := w.Get("defaults")
			if enc(d) != enc(DefaultsObject()) {
				t.Errorf("defaults differ: %s", enc(d))
			}
			continue
		case "validate":
			o := jsonx.NewObject()
			v, err := Validate(c.Args[0])
			if err != nil {
				got = jsonx.Obj("error", true, "message", err.Error())
			} else {
				_ = o
				var val any = v
				if c.Args[0] != nil {
					val = c.Args[0]
				} else {
					val = jsonx.NewObject()
				}
				got = jsonx.Obj("ok", val)
			}
		case "settings":
			s, err := SettingsFor(c.Args[0].(*jsonx.Object))
			if err != nil {
				got = jsonx.Obj("error", true, "message", err.Error())
			} else {
				got = jsonx.Obj("ok", settingsObj(s))
			}
		case "threshold":
			cfg := c.Args[0].(*jsonx.Object)
			s, err := SettingsFor(cfg)
			if err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			if !c.Args[1].(bool) {
				s.Threshold = nil
			}
			var r any
			if th := Threshold(cfg, s); th != nil {
				r = *th
			}
			got = jsonx.Obj("ok", r)
		case "text":
			got = Text(c.Args[0])
		case "estimate":
			got = int64(Estimate(c.Args[0]))
		case "fingerprint":
			got = jsonx.Obj("ok", Fingerprint(c.Args[0]))
		case "calls_and_results":
			a, b := CallsAndResults(c.Args[0])
			if a == nil {
				a = []any{}
			}
			if b == nil {
				b = []any{}
			}
			got = []any{a, b}
		case "user_start":
			got = UserStart(c.Args[0])
		case "prepare":
			p := Prepare(c.Args[0].([]any), i64(c.Args[1]))
			if p == nil {
				got = jsonx.Obj("ok", nil)
			} else {
				got = jsonx.Obj("ok", jsonx.Obj("cut", int64(p.Cut), "previous", p.Previous, "history", p.History,
					"prefix", p.Prefix, "kept", p.Kept))
			}
		case "serialize", "prompt":
			conv, _ := c.Args[2].([]any)
			p := stub{name: c.Args[1].(string), converted: conv}
			if c.Fn == "serialize" {
				got = Serialize(c.Args[0].([]any), p)
			} else {
				got = Prompt(c.Args[0].([]any), p, c.Args[3].(string), c.Args[4].(bool))
			}
		case "overflow":
			status := 0
			if c.Args[0] != nil {
				status = int(i64(c.Args[0]))
			}
			code, _ := c.Args[1].(string)
			got = Overflow(status, code, c.Args[2].(string))
		case "usage_checkpoint":
			got = UsageCheckpoint(Context{Items: c.Args[0].([]any), Model: c.Args[1], Provider: c.Args[2].(string),
				Prompt: c.Args[3], Tools: c.Args[4]})
		case "context_tokens":
			got = ContextTokens(Context{Items: c.Args[0].([]any), Model: c.Args[1], Provider: c.Args[2].(string),
				Prompt: c.Args[3], Tools: c.Args[4], CompactionUsage: c.Args[5]})
		default:
			t.Fatalf("unknown fn %s", c.Fn)
		}
		if g := enc(got); g != want {
			t.Errorf("%s %s:\n got %.400s\nwant %.400s", c.Fn, c.Name, g, want)
		}
	}
	t.Logf("checked %v", counts)
	if len(counts) < 14 {
		t.Errorf("only %d functions covered", len(counts))
	}
}
