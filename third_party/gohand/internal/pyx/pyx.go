// Package pyx holds the small pieces of Python semantics the runtime relies on that Go lacks: truthiness, str()/repr()
// of JSON values, float()/int() string parsing, str.strip whitespace, str.upper, and bytes.decode("utf-8", "replace").
// Values are jsonx values (nil, bool, string, int64, *big.Int, float64, []any, *jsonx.Object).
package pyx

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

// Truthy is Python's bool(v).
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
	case *big.Int:
		return x.Sign() != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *jsonx.Object:
		return x.Len() > 0
	}
	return true
}

// Str is Python's str(v).
func Str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return Repr(v)
}

// Repr is Python's repr(v).
func Repr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return reprString(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case *big.Int:
		return x.String()
	case float64:
		return jsonx.FloatRepr(x, false)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = Repr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *jsonx.Object:
		var parts []string
		x.Each(func(k string, e any) bool {
			parts = append(parts, reprString(k)+": "+Repr(e))
			return true
		})
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// DecodeCodePoints splits a (WTF-8) Go string into code points; a lone surrogate (ED A0..BF xx) is one code point.
func DecodeCodePoints(s string) []rune {
	out := make([]rune, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] == 0xED && i+2 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2]&0xC0 == 0x80 {
			out = append(out, 0xD000|rune(s[i+1]&0x3F)<<6|rune(s[i+2]&0x3F))
			i += 3
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		out = append(out, r)
		i += w
	}
	return out
}

func reprString(s string) string {
	rs := DecodeCodePoints(s)
	quote := byte('\'')
	hasS, hasD := false, false
	for _, r := range rs {
		if r == '\'' {
			hasS = true
		} else if r == '"' {
			hasD = true
		}
	}
	if hasS && !hasD {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range rs {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x7f:
			b.WriteRune(r)
		case r >= 0xD800 && r <= 0xDFFF:
			fmt.Fprintf(&b, `\u%04x`, r)
		case r == ' ' || unicode.IsPrint(r):
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// IsSpace is Python's str.isspace for one code point.
func IsSpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0d, r >= 0x1c && r <= 0x20:
		return true
	case r == 0x85, r == 0xa0, r == 0x1680, r >= 0x2000 && r <= 0x200a, r == 0x2028, r == 0x2029, r == 0x202f,
		r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

// Strip is str.strip() with no argument.
func Strip(s string) string { return strings.TrimFunc(s, IsSpace) }

// digitValue returns the decimal value of a Unicode Nd character (Python's int()/float() accept them).
func digitValue(r rune) (int, bool) {
	if r >= '0' && r <= '9' {
		return int(r - '0'), true
	}
	if r < 0x80 || !unicode.Is(unicode.Nd, r) {
		return 0, false
	}
	z := r
	for unicode.Is(unicode.Nd, z-1) {
		z--
	}
	return int(r-z) % 10, true
}

// asciiNumber strips whitespace and maps Unicode decimal digits to ASCII; ok is false on any other non-ASCII rune.
func asciiNumber(s string) (string, bool) {
	s = Strip(s)
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 {
			b.WriteRune(r)
		} else if d, ok := digitValue(r); ok {
			b.WriteByte(byte('0' + d))
		} else {
			return "", false
		}
	}
	return b.String(), true
}

func digitGroups(s string) (string, bool) { // "1_000" -> "1000"; underscores only between digits
	if s == "" {
		return "", true
	}
	if s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '_' {
			if !(s[i-1] >= '0' && s[i-1] <= '9' && s[i+1] >= '0' && s[i+1] <= '9') {
				return "", false
			}
		} else if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	return strings.ReplaceAll(s, "_", ""), true
}

// ParseFloat is Python's float(str): ok is false where Python raises ValueError. Overflow gives +-Inf, like Python.
func ParseFloat(s string) (float64, bool) {
	t, ok := asciiNumber(s)
	if !ok || t == "" {
		return 0, false
	}
	sign := 1.0
	body := t
	if body[0] == '+' || body[0] == '-' {
		if body[0] == '-' {
			sign = -1
		}
		body = body[1:]
	}
	switch strings.ToLower(body) {
	case "inf", "infinity":
		return sign * math.Inf(1), true
	case "nan":
		return math.NaN(), true
	}
	mant, exp := body, ""
	if i := strings.IndexAny(body, "eE"); i >= 0 {
		mant, exp = body[:i], body[i+1:]
		if exp == "" {
			return 0, false
		}
		es := ""
		if exp[0] == '+' || exp[0] == '-' {
			es, exp = exp[:1], exp[1:]
		}
		d, ok := digitGroups(exp)
		if !ok || d == "" {
			return 0, false
		}
		exp = "e" + es + d
	}
	ip, fp, dot := mant, "", false
	if i := strings.IndexByte(mant, '.'); i >= 0 {
		ip, fp, dot = mant[:i], mant[i+1:], true
	}
	ipd, ok1 := digitGroups(ip)
	fpd, ok2 := digitGroups(fp)
	if !ok1 || !ok2 || ipd+fpd == "" {
		return 0, false
	}
	txt := ipd
	if dot {
		txt += "." + fpd
	}
	f, err := strconv.ParseFloat(txt+exp, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
			return 0, false
		}
	}
	return sign * f, true
}

// ParseInt is Python's int(str) (base 10): ok is false where Python raises ValueError.
func ParseInt(s string) (*big.Int, bool) {
	t, ok := asciiNumber(s)
	if !ok || t == "" {
		return nil, false
	}
	neg := false
	if t[0] == '+' || t[0] == '-' {
		neg = t[0] == '-'
		t = t[1:]
	}
	d, ok := digitGroups(t)
	if !ok || d == "" {
		return nil, false
	}
	n, ok := new(big.Int).SetString(d, 10)
	if !ok {
		return nil, false
	}
	if neg {
		n.Neg(n)
	}
	return n, true
}

// Error mimics an uncaught Python exception.
type Error struct{ Type, Msg string }

func (e *Error) Error() string { return e.Type + ": " + e.Msg }

// Float is Python's float(v) for a JSON value. Errors: TypeError, ValueError, OverflowError (an *Error).
func Float(v any) (float64, error) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case int64:
		return float64(x), nil
	case int:
		return float64(x), nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		if math.IsInf(f, 0) {
			return 0, &Error{"OverflowError", "int too large to convert to float"}
		}
		return f, nil
	case float64:
		return x, nil
	case string:
		f, ok := ParseFloat(x)
		if !ok {
			return 0, &Error{"ValueError", "could not convert string to float: " + reprString(x)}
		}
		return f, nil
	}
	return 0, &Error{"TypeError", "float() argument must be a string or a real number"}
}

// IntOfFloat is int(f): truncation toward zero, arbitrary precision.
func IntOfFloat(f float64) (*big.Int, error) {
	if math.IsNaN(f) {
		return nil, &Error{"ValueError", "cannot convert float NaN to integer"}
	}
	if math.IsInf(f, 0) {
		return nil, &Error{"OverflowError", "cannot convert float infinity to integer"}
	}
	n, _ := new(big.Float).SetFloat64(math.Trunc(f)).Int(nil)
	return n, nil
}

// Int is Python's int(v) for a JSON value (strings parsed as base-10 integers, floats truncated).
func Int(v any) (*big.Int, error) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), nil
		}
		return big.NewInt(0), nil
	case int64:
		return big.NewInt(x), nil
	case int:
		return big.NewInt(int64(x)), nil
	case *big.Int:
		return x, nil
	case float64:
		return IntOfFloat(x)
	case string:
		n, ok := ParseInt(x)
		if !ok {
			return nil, &Error{"ValueError", "invalid literal for int() with base 10: " + reprString(x)}
		}
		return n, nil
	}
	return nil, &Error{"TypeError", "int() argument must be a string or a real number"}
}

// ClampInt64 narrows a big integer, saturating (callers use it for limits where only the ordering matters).
func ClampInt64(n *big.Int) int64 {
	if n.IsInt64() {
		return n.Int64()
	}
	if n.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

// Upper is str.upper() (full case mapping, so "ß" becomes "SS").
func Upper(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToUpper(s)
	}
	var b strings.Builder
	for _, r := range DecodeCodePoints(s) {
		if u, ok := upperMap[r]; ok {
			b.WriteString(u)
		} else if r >= 0xD800 && r <= 0xDFFF {
			b.WriteString(string([]byte{0xED, byte(0x80 | (r>>6)&0x3F), byte(0x80 | r&0x3F)}))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// DecodeReplace is bytes.decode("utf-8", errors="replace"): one U+FFFD per maximal invalid subpart.
func DecodeReplace(b []byte) string {
	var out strings.Builder
	out.Grow(len(b))
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			out.WriteByte(c)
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
			out.WriteString("�")
			i++
			continue
		}
		n := 1
		for ; n <= need; n++ {
			if i+n >= len(b) {
				break
			}
			d := b[i+n]
			l, h := byte(0x80), byte(0xBF)
			if n == 1 {
				l, h = lo, hi
			}
			if d < l || d > h {
				break
			}
		}
		if n > need {
			out.Write(b[i : i+need+1])
			i += need + 1
		} else {
			out.WriteString("�")
			i += n
		}
	}
	return out.String()
}

// Lower is str.lower() for the ASCII-comparison uses here (inherit values).
func Lower(s string) string { return strings.ToLower(s) }

// EncodeCodePoints is the inverse of DecodeCodePoints (surrogates become their 3-byte WTF-8 form).
func EncodeCodePoints(rs []rune) string {
	var b strings.Builder
	for _, r := range rs {
		if r >= 0xD800 && r <= 0xDFFF {
			b.WriteString(string([]byte{0xED, byte(0x80 | (r>>6)&0x3F), byte(0x80 | r&0x3F)}))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
