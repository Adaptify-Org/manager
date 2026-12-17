// Package common holds what every provider shares (providers.py lines 1-220): the stream/HTTP exceptions, SSE
// parsing, the Responses stream assembler, Retry-After parsing, idle limits, image sniffing and a few Python-value
// helpers (truthiness, float()/int()/str() of a decoded JSON value) so the ports keep Python's semantics.
package common

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Truthy is Python bool(v) for a decoded JSON value.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case int:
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

// TypeName is type(v).__name__.
func TypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int64, int, *big.Int:
		return "int"
	case float64:
		return "float"
	case []any:
		return "list"
	case *jsonx.Object:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}

// PyStr is str(v).
func PyStr(v any) string {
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
	case int:
		return strconv.Itoa(x)
	case *big.Int:
		return x.String()
	case float64:
		return jsonx.FloatRepr(x, false)
	}
	s, err := jsonx.Marshal(v, jsonx.NoASCII)
	if err != nil {
		return fmt.Sprint(v)
	}
	return s
}

// pyFloatText parses the text forms Python's float() accepts.
func pyFloatText(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, "xXpP") {
		return 0, false
	}
	if strings.Contains(s, "_") {
		for i := 0; i < len(s); i++ {
			if s[i] == '_' && (i == 0 || i == len(s)-1 || s[i-1] < '0' || s[i-1] > '9' || s[i+1] < '0' || s[i+1] > '9') {
				return 0, false
			}
		}
		s = strings.ReplaceAll(s, "_", "")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true // overflow gives +-Inf like Python
		}
		return 0, false
	}
	return f, true
}

// PyFloat is float(v); ok is false where Python raises (ValueError/TypeError).
func PyFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case float64:
		return x, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, true
	case string:
		return pyFloatText(x)
	}
	return 0, false
}

// PyInt is int(v); ok is false where Python raises.
func PyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(x), "_", "")
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// Runes is s[:n] by code points.
func Runes(s string, n int) string {
	i := 0
	for ; n > 0 && i < len(s); n-- {
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return s[:i]
}

// Copy is dict(o): a shallow copy.
func Copy(o *jsonx.Object) *jsonx.Object {
	c := jsonx.NewObject()
	o.Each(func(k string, v any) bool { c.Set(k, v); return true })
	return c
}

// Obj returns v as an object, or an empty one (Python `v or {}` for the dict case used in the runtime).
func Obj(v any) *jsonx.Object {
	if o, ok := v.(*jsonx.Object); ok {
		return o
	}
	return jsonx.NewObject()
}

// Get is d.get(k) on a possibly nil object.
func Get(o *jsonx.Object, k string) any {
	if o == nil {
		return nil
	}
	v, _ := o.Get(k)
	return v
}

// Str is v when it is a string, "" otherwise (for .get("type") comparisons).
func Str(v any) string {
	s, _ := v.(string)
	return s
}

// DecodeReplace is bytes.decode("utf-8", "replace"): one U+FFFD per maximal invalid subpart (what
// strings.ToValidUTF8 and range-over-string do differently for truncated sequences).
func DecodeReplace(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			sb.WriteByte(c)
			i++
			continue
		}
		var need int
		lo, hi := byte(0x80), byte(0xBF)
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c == 0xE0:
			need, lo = 2, 0xA0
		case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
			need = 2
		case c == 0xED:
			need, hi = 2, 0x9F
		case c == 0xF0:
			need, lo = 3, 0x90
		case c >= 0xF1 && c <= 0xF3:
			need = 3
		case c == 0xF4:
			need, hi = 3, 0x8F
		default:
			sb.WriteString("�")
			i++
			continue
		}
		j := i + 1
		ok := true
		for k := 0; k < need; k++ {
			if j >= len(b) || b[j] < lo || b[j] > hi {
				ok = false
				break
			}
			lo, hi = 0x80, 0xBF
			j++
		}
		if ok {
			sb.Write(b[i:j])
		} else {
			sb.WriteString("�")
		}
		i = j
	}
	return sb.String()
}
