package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Object and the Python-ish helpers below. JSON values are jsonx values: nil, bool, string, int64, *big.Int,
// float64, []any, *jsonx.Object.
type Object = jsonx.Object

func obj(kv ...any) *Object { return jsonx.Obj(kv...) }

// truthy is Python's bool(v).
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
	case int:
		return x != 0
	case *big.Int:
		return x.Sign() != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *Object:
		return x.Len() > 0
	}
	return true
}

// getAny is dict.get(k) (nil when absent) on an *Object; a non-object yields nil.
func getAny(o any, k string) any {
	if ob, ok := o.(*Object); ok {
		v, _ := ob.Get(k)
		return v
	}
	return nil
}

func hasKey(o *Object, k string) bool { _, ok := o.Get(k); return ok }

// getOr is dict.get(k, d): d only when the key is absent.
func getOr(o *Object, k string, d any) any {
	if v, ok := o.Get(k); ok {
		return v
	}
	return d
}

// orElse is Python's `a or b`.
func orElse(a, b any) any {
	if truthy(a) {
		return a
	}
	return b
}

// pyStr is str(v) for the JSON value shapes.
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
	case int:
		return strconv.Itoa(x)
	case *big.Int:
		return x.String()
	case float64:
		return jsonx.FloatRepr(x, false)
	}
	s, err := jsonx.Dumps(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return s
}

// strOr is str(v or "").
func strOr(v any) string {
	if !truthy(v) {
		return ""
	}
	return pyStr(v)
}

func pyTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int64, *big.Int, int:
		return "int"
	case float64:
		return "float"
	case []any:
		return "list"
	case *Object:
		return "dict"
	}
	return "object"
}

// toInt is int(v); a value Python could not convert gives ok=false.
func toInt(v any) (int64, bool) {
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
	case *big.Int:
		return x.Int64(), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	case string:
		s := strings.TrimSpace(strings.ReplaceAll(x, "_", ""))
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func intOr0(v any) int64 { n, _ := toInt(v); return n }

// toFloat is float(v).
func toFloat(v any) (float64, bool) {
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
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, true
	case float64:
		return x, true
	case string:
		return parseFloatPy(x)
	}
	return 0, false
}

func parseFloatPy(s string) (float64, bool) {
	s = strings.TrimFunc(s, unicode.IsSpace)
	s = strings.Map(func(r rune) rune { // Python float() accepts any Unicode decimal digit
		if r > 127 && unicode.IsDigit(r) {
			start := r
			for unicode.IsDigit(start - 1) {
				start--
			}
			return '0' + (r-start)%10
		}
		return r
	}, s)
	if s == "" || strings.ContainsAny(s, "xXpP") {
		return 0, false
	}
	if strings.Contains(s, "_") {
		b := []byte(s)
		for i, c := range b {
			if c == '_' && (i == 0 || i == len(b)-1 || b[i-1] < '0' || b[i-1] > '9' || b[i+1] < '0' || b[i+1] > '9') {
				return 0, false
			}
		}
		s = strings.ReplaceAll(s, "_", "")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

// pyEqual is Python == on JSON values (1 == 1.0, True == 1).
func pyEqual(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !pyEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Object:
		y, ok := b.(*Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		eq := true
		x.Each(func(k string, v any) bool {
			w, ok := y.Get(k)
			if !ok || !pyEqual(v, w) {
				eq = false
			}
			return eq
		})
		return eq
	}
	fa, oka := numOf(a)
	fb, okb := numOf(b)
	if oka && okb {
		if ba, ok := a.(*big.Int); ok {
			if bb, ok := b.(*big.Int); ok {
				return ba.Cmp(bb) == 0
			}
		}
		return fa == fb
	}
	return false
}

func numOf(v any) (float64, bool) {
	switch v.(type) {
	case bool, int64, int, *big.Int, float64:
		return toFloat(v)
	}
	return 0, false
}

// copyObj is dict(o).
func copyObj(o *Object) *Object {
	n := jsonx.NewObject()
	o.Each(func(k string, v any) bool { n.Set(k, v); return true })
	return n
}

// merged is {**a, k: v} for one extra pair.
func merged(a *Object, k string, v any) *Object {
	n := copyObj(a)
	n.Set(k, v)
	return n
}

// ---- strings by code point ---------------------------------------------------------------------------------------- #
func runeSlice(s string, from, to int) string {
	r := []rune(s)
	if to > len(r) {
		to = len(r)
	}
	if from > to {
		return ""
	}
	return string(r[from:to])
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// decodeReplace is bytes.decode("utf-8", "replace"): one U+FFFD per maximal invalid subpart (Python's and the
// Unicode recommendation's rule), unlike Go's one per byte.
func decodeReplace(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			sb.WriteByte(c)
			i++
			continue
		}
		if r, w := utf8.DecodeRune(b[i:]); r != utf8.RuneError || w > 1 {
			sb.Write(b[i : i+w])
			i += w
			continue
		}
		// invalid: take the longest prefix of a well-formed sequence
		lo, hi, need := byte(0x80), byte(0xBF), 0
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
		}
		j := i + 1
		for k := 0; k < need && j < len(b); k++ {
			if b[j] < lo || b[j] > hi {
				break
			}
			lo, hi = 0x80, 0xBF
			j++
		}
		sb.WriteString("�")
		i = j
	}
	return sb.String()
}

// retryAfterValue is _retry_after for a raw Retry-After value (a number or an HTTP date string).
func retryAfterValue(raw any) *float64 {
	var seconds float64
	if f, ok := toFloat(raw); ok {
		seconds = f
	} else if s, ok := raw.(string); ok {
		t, err := parseDate(s)
		if err != nil {
			return nil
		}
		seconds = float64(t.UnixNano())/1e9 - float64(time.Now().UnixNano())/1e9
	} else {
		return nil
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return nil
	}
	if seconds < 0 {
		seconds = 0
	}
	return &seconds
}

func parseDate(s string) (time.Time, error) {
	if t, err := mail.ParseDate(s); err == nil {
		return t, nil
	}
	return http.ParseTime(s)
}

// RetryAfter is providers._retry_after on response headers (case-insensitive lookup).
func RetryAfter(h http.Header) *float64 {
	if h == nil {
		return nil
	}
	raw := h.Get("Retry-After")
	if raw == "" {
		return nil
	}
	return retryAfterValue(raw)
}
