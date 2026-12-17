// Package loop is the Go port of freehand/runtime/agent.py: the ReAct loop, session files, meta, pricing, the retry
// ladder, error classification and the crash path. Values (items, config, meta) are jsonx values so key order and
// int/float kinds survive the round trip through the session files.
package loop

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// LongContextAbove: a request with more input tokens than this is billed entirely at its "long" rates.
const LongContextAbove = 272_000

type pricingRow struct {
	name string
	rate *jsonx.Object
}

// pm is _per_million. The arguments are runtime values on purpose: the divisions are done in float64 like Python.
func pm(inp, cached, write, out float64) *jsonx.Object {
	return jsonx.Obj("input", inp/1e6, "cached_input", cached/1e6, "cache_write", write/1e6, "output", out/1e6)
}

// pmLong is {**base, "long": long, "long_above": above?}.
func pmLong(base, long *jsonx.Object, above int64) *jsonx.Object {
	o := jsonx.NewObject()
	base.Each(func(k string, v any) bool { o.Set(k, v); return true })
	o.Set("long", long)
	if above != 0 {
		o.Set("long_above", above)
	}
	return o
}

// Pricing is PRICING: USD per token by (base) model name.
func Pricing(name string) (*jsonx.Object, bool) {
	for _, r := range pricingRows {
		if r.name == name {
			return r.rate, true
		}
	}
	return nil, false
}

// BaseModel is base_model(): the model's own name without a gateway or provider prefix.
func BaseModel(model any) string {
	name := ""
	if pyx.Truthy(model) {
		name = pyx.Str(model)
	}
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	slug := name
	if i := strings.LastIndex(slug, "/"); i >= 0 {
		slug = slug[i+1:]
	}
	if i := strings.Index(slug, ":"); i >= 0 {
		slug = slug[:i]
	}
	low := pyx.Lower(slug)
	if _, ok := Pricing(low); ok {
		return low
	}
	for _, fam := range []string{"claude-", "gemini-", "deepseek-", "kimi-", "qwen", "glm-", "minimax-", "grok-"} {
		if i := strings.Index(low, fam); i >= 0 {
			return low[i:]
		}
	}
	best, found := slug, false
	for _, r := range pricingRows {
		if strings.HasSuffix(low, "-"+r.name) && (!found || len(r.name) > len(best)) {
			best, found = r.name, true
		}
	}
	return best
}

// cachedPricing is cached_pricing(): per-token pricing from models.json, when the model is not in PRICING.
func cachedPricing(model string) *jsonx.Object {
	raw, err := os.ReadFile(filepath.Join(auth.Home(), "models.json"))
	if err != nil {
		return nil
	}
	data, err := jsonx.UnmarshalBytes(raw)
	if err != nil {
		return nil
	}
	d, ok := data.(*jsonx.Object)
	if !ok {
		return nil
	}
	mv, _ := d.Get("models")
	models, ok := mv.(*jsonx.Object)
	if !ok {
		return nil
	}
	bm := BaseModel(model)
	for _, key := range []string{model, bm, pyx.Lower(bm)} {
		if e, ok := models.Get(key); ok {
			if eo, ok := e.(*jsonx.Object); ok {
				if p, ok := eo.Get("pricing"); ok {
					if po, ok := p.(*jsonx.Object); ok {
						return po
					}
				}
			}
		}
	}
	return nil
}

// rateOf is float(rate.get(key, default)); err is Python's TypeError/ValueError.
func rateOf(rate *jsonx.Object, key string, def any) (float64, error) {
	v, ok := rate.Get(key)
	if !ok {
		v = def
	}
	return pyx.Float(v)
}

// Cost is the USD cost of one call from a pricing object (account()'s formula). FMA is kept out by converting
// every product to float64 before the sum.
func Cost(pr *jsonx.Object, inp, cached, written, out int64) (float64, error) {
	rate := pr
	if l, _ := pr.Get("long"); pyx.Truthy(l) {
		above := int64(LongContextAbove)
		if la, _ := pr.Get("long_above"); pyx.Truthy(la) {
			n, err := pyx.Int(la)
			if err != nil {
				return 0, err
			}
			above = pyx.ClampInt64(n)
		}
		if inp > above {
			lo, ok := l.(*jsonx.Object)
			if !ok {
				return 0, &pyx.Error{Type: "AttributeError", Msg: "'" + typeName(l) + "' object has no attribute 'get'"}
			}
			rate = lo
		}
	}
	plain := inp - cached - written
	if plain < 0 {
		plain = 0
	}
	in, err := rateOf(rate, "input", int64(0))
	if err != nil {
		return 0, err
	}
	ci, err := rateOf(rate, "cached_input", int64(0))
	if err != nil {
		return 0, err
	}
	var wdef any = int64(0)
	if v, ok := rate.Get("input"); ok {
		wdef = v
	}
	cw, err := rateOf(rate, "cache_write", wdef)
	if err != nil {
		return 0, err
	}
	o, err := rateOf(rate, "output", int64(0))
	if err != nil {
		return 0, err
	}
	cost := float64(float64(plain) * in)
	cost = cost + float64(float64(cached)*ci)
	cost = cost + float64(float64(written)*cw)
	cost = cost + float64(float64(out)*o)
	return cost, nil
}
