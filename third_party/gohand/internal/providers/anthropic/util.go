// Package anthropic is the Go port of the Anthropic provider of Freehand's providers.py: the transcript is the
// Messages API `messages` list, kept in the API's own format. Instead of the official SDK it speaks HTTP itself and
// reproduces the Python SDK's wire format (body key order, headers, stream assembly, error bodies) byte for byte.
//
// Values are jsonx values: *jsonx.Object (ordered), []any, string, int64, float64, bool, nil.
package anthropic

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Obj is an ordered JSON object.
type Obj = *jsonx.Object

func asObj(v any) (Obj, bool) { o, ok := v.(*jsonx.Object); return o, ok }
func asList(v any) ([]any, bool) {
	l, ok := v.([]any)
	return l, ok
}

// get is dict.get(k): nil when v is not an object or the key is absent.
func get(v any, k string) any {
	if o, ok := v.(*jsonx.Object); ok {
		x, _ := o.Get(k)
		return x
	}
	return nil
}

func has(v any, k string) bool {
	if o, ok := v.(*jsonx.Object); ok {
		_, ok := o.Get(k)
		return ok
	}
	return false
}

// getOr is dict.get(k, def).
func getOr(v any, k string, def any) any {
	if o, ok := v.(*jsonx.Object); ok {
		if x, ok := o.Get(k); ok {
			return x
		}
	}
	return def
}

func isStr(v any, s string) bool { x, ok := v.(string); return ok && x == s }

// truthy is Python truthiness for JSON values.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case *big.Int:
		return x.Sign() != 0
	case []any:
		return len(x) > 0
	case *jsonx.Object:
		return x.Len() > 0
	}
	return true
}

// pyStr is str(v) for the value kinds that occur.
func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case *big.Int:
		return x.String()
	case float64:
		return jsonx.FloatRepr(x, false)
	}
	return fmt.Sprint(v)
}

// toInt is int(v) for numbers and numeric strings; ok=false where Python would raise.
func toInt(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func copyObj(o Obj) Obj {
	c := jsonx.NewObject()
	o.Each(func(k string, v any) bool { c.Set(k, v); return true })
	return c
}

// with is {**o, k: v}: a copy with the key set (an existing key keeps its position).
func with(o Obj, kv ...any) Obj {
	c := copyObj(o)
	for i := 0; i+1 < len(kv); i += 2 {
		c.Set(kv[i].(string), kv[i+1])
	}
	return c
}

func dumps(v any) string {
	s, err := jsonx.Dumps(v)
	if err != nil {
		panic(err)
	}
	return s
}

// idKey makes ids (strings, or None) usable as set members.
func idKey(v any) string {
	switch x := v.(type) {
	case nil:
		return "n"
	case string:
		return "s" + x
	}
	return "o" + pyStr(v)
}

// pyRepr is repr(str).
func pyRepr(s string) string {
	q := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		q = '"'
	}
	var b strings.Builder
	b.WriteByte(q)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case r == rune(q) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x7f:
			b.WriteRune(r)
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\udc%02x`, s[i-1])
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(q)
	return b.String()
}
