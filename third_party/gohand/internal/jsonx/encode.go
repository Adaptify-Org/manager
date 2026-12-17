package jsonx

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Options mirror json.dumps arguments.
type Options struct {
	Indent      int    // used only when UseIndent (Python indent=N); items then separate with "," + newline
	UseIndent   bool   // Python indent is not None
	ItemSep     string // "" selects the default: ", " (or "," when UseIndent)
	KeySep      string // "" selects the default ": "
	EnsureASCII bool
	SortKeys    bool
}

// Presets for the modes the runtime uses.
var (
	// Default is json.dumps(v): ensure_ascii=True, ", " and ": ".
	Default = Options{EnsureASCII: true}
	// NoASCII is json.dumps(v, ensure_ascii=False).
	NoASCII = Options{}
	// NoASCIISorted is json.dumps(v, ensure_ascii=False, sort_keys=True).
	NoASCIISorted = Options{SortKeys: true}
	// Indent1 is json.dumps(v, indent=1, ensure_ascii=False) (agent.write_json).
	Indent1 = Options{UseIndent: true, Indent: 1}
	// Indent1ASCII is json.dumps(v, indent=1) (auth store).
	Indent1ASCII = Options{UseIndent: true, Indent: 1, EnsureASCII: true}
	// Compact is json.dumps(v, ensure_ascii=False, separators=(",", ":")) (calltrace).
	Compact = Options{ItemSep: ",", KeySep: ":"}
)

// Marshal encodes like Python json.dumps with the given options.
func Marshal(v any, o Options) (string, error) {
	e := &encoder{o: o}
	if o.ItemSep == "" {
		e.item = ", "
		if o.UseIndent {
			e.item = ","
		}
	} else {
		e.item = o.ItemSep
	}
	e.key = o.KeySep
	if e.key == "" {
		e.key = ": "
	}
	if err := e.value(v, 0); err != nil {
		return "", err
	}
	return e.b.String(), nil
}

// Dumps is json.dumps(v).
func Dumps(v any) (string, error) { return Marshal(v, Default) }

// MustMarshal panics on unsupported values; for fixed shapes in the runtime.
func MustMarshal(v any, o Options) string {
	s, err := Marshal(v, o)
	if err != nil {
		panic(err)
	}
	return s
}

type encoder struct {
	b    strings.Builder
	o    Options
	item string
	key  string
}

func (e *encoder) nl(level int) {
	e.b.WriteByte('\n')
	for i := 0; i < level*e.o.Indent; i++ {
		e.b.WriteByte(' ')
	}
}

func (e *encoder) value(v any, level int) error {
	switch x := v.(type) {
	case nil:
		e.b.WriteString("null")
	case bool:
		if x {
			e.b.WriteString("true")
		} else {
			e.b.WriteString("false")
		}
	case string:
		e.str(x)
	case int:
		e.b.WriteString(strconv.FormatInt(int64(x), 10))
	case int64:
		e.b.WriteString(strconv.FormatInt(x, 10))
	case int32:
		e.b.WriteString(strconv.FormatInt(int64(x), 10))
	case uint64:
		e.b.WriteString(strconv.FormatUint(x, 10))
	case *big.Int:
		e.b.WriteString(x.String())
	case float64:
		e.b.WriteString(FloatRepr(x, true))
	case float32:
		e.b.WriteString(FloatRepr(float64(x), true))
	case []any:
		return e.list(x, level)
	case *Object:
		return e.object(x.keys, func(k string) any { return x.vals[k] }, level)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return e.object(keys, func(k string) any { return x[k] }, level)
	default:
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			e.b.WriteString(strconv.FormatInt(rv.Int(), 10))
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			e.b.WriteString(strconv.FormatUint(rv.Uint(), 10))
		case reflect.Slice:
			l := make([]any, rv.Len())
			for i := range l {
				l[i] = rv.Index(i).Interface()
			}
			return e.list(l, level)
		default:
			return fmt.Errorf("jsonx: unsupported type %T", v)
		}
	}
	return nil
}

func (e *encoder) list(l []any, level int) error {
	if len(l) == 0 {
		e.b.WriteString("[]")
		return nil
	}
	e.b.WriteByte('[')
	if e.o.UseIndent {
		e.nl(level + 1)
	}
	for i, x := range l {
		if i > 0 {
			e.b.WriteString(e.item)
			if e.o.UseIndent {
				e.nl(level + 1)
			}
		}
		if err := e.value(x, level+1); err != nil {
			return err
		}
	}
	if e.o.UseIndent {
		e.nl(level)
	}
	e.b.WriteByte(']')
	return nil
}

func (e *encoder) object(keys []string, get func(string) any, level int) error {
	if len(keys) == 0 {
		e.b.WriteString("{}")
		return nil
	}
	if e.o.SortKeys {
		keys = append([]string(nil), keys...)
		sort.Strings(keys) // UTF-8 byte order == code point order, as Python sorts str
	}
	e.b.WriteByte('{')
	if e.o.UseIndent {
		e.nl(level + 1)
	}
	for i, k := range keys {
		if i > 0 {
			e.b.WriteString(e.item)
			if e.o.UseIndent {
				e.nl(level + 1)
			}
		}
		e.str(k)
		e.b.WriteString(e.key)
		if err := e.value(get(k), level+1); err != nil {
			return err
		}
	}
	if e.o.UseIndent {
		e.nl(level)
	}
	e.b.WriteByte('}')
	return nil
}

const hexd = "0123456789abcdef"

func (e *encoder) u4(c rune) {
	e.b.WriteString(`\u`)
	e.b.WriteByte(hexd[c>>12&15])
	e.b.WriteByte(hexd[c>>8&15])
	e.b.WriteByte(hexd[c>>4&15])
	e.b.WriteByte(hexd[c&15])
}

// str writes a JSON string exactly like Python's encode_basestring(_ascii). U+2028/9 and 0x7f are never escaped
// when ensure_ascii is False; with ensure_ascii every non-printable-ASCII char is \uXXXX (lowercase hex).
func (e *encoder) str(s string) {
	e.b.WriteByte('"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			i++
			switch c {
			case '"':
				e.b.WriteString(`\"`)
			case '\\':
				e.b.WriteString(`\\`)
			case '\n':
				e.b.WriteString(`\n`)
			case '\r':
				e.b.WriteString(`\r`)
			case '\t':
				e.b.WriteString(`\t`)
			case '\b':
				e.b.WriteString(`\b`)
			case '\f':
				e.b.WriteString(`\f`)
			default:
				if c < 0x20 || (e.o.EnsureASCII && c == 0x7f) {
					e.u4(rune(c))
				} else {
					e.b.WriteByte(c)
				}
			}
			continue
		}
		// WTF-8 lone surrogate
		if c == 0xED && i+2 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2]&0xC0 == 0x80 {
			sur := rune(0xD000) | rune(s[i+1]&0x3F)<<6 | rune(s[i+2]&0x3F)
			if e.o.EnsureASCII {
				e.u4(sur)
			} else {
				e.b.WriteString(s[i : i+3])
			}
			i += 3
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && w == 1 {
			// invalid UTF-8 cannot occur in a Python str; decode with errors="replace" upstream. Be lenient.
			if e.o.EnsureASCII {
				e.u4(0xFFFD)
			} else {
				e.b.WriteString("�")
			}
			i++
			continue
		}
		if e.o.EnsureASCII {
			if r >= 0x10000 {
				r -= 0x10000
				e.u4(0xD800 | r>>10)
				e.u4(0xDC00 | r&0x3FF)
			} else {
				e.u4(r)
			}
		} else {
			e.b.WriteString(s[i : i+w])
		}
		i += w
	}
	e.b.WriteByte('"')
}

// ErrNaN is returned by nothing today (Python allow_nan=True is the default); kept for strict callers.
var ErrNaN = errors.New("jsonx: NaN/Infinity not allowed")

// FloatRepr is Python's repr(float). When json is true NaN/inf print as JSON.dumps does (NaN, Infinity,
// -Infinity); otherwise as repr does (nan, inf, -inf).
func FloatRepr(f float64, json bool) string {
	switch {
	case math.IsNaN(f):
		if json {
			return "NaN"
		}
		return "nan"
	case math.IsInf(f, 1):
		if json {
			return "Infinity"
		}
		return "inf"
	case math.IsInf(f, -1):
		if json {
			return "-Infinity"
		}
		return "-inf"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	// shortest round-trip digits
	s := strconv.FormatFloat(f, 'e', -1, 64) // [-]d[.ddd]e[+-]XX
	neg := ""
	if s[0] == '-' {
		neg = "-"
		s = s[1:]
	}
	ep := strings.IndexByte(s, 'e')
	mant, exps := s[:ep], s[ep+1:]
	exp, _ := strconv.Atoi(exps)
	digits := strings.Replace(mant, ".", "", 1)
	decpt := exp + 1 // value = 0.DIGITS * 10^decpt
	var out string
	if decpt > 16 || decpt <= -4 {
		out = digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		es := strconv.Itoa(exp)
		if len(es) < 2 {
			es = "0" + es
		}
		out += "e" + sign + es
	} else if decpt <= 0 {
		out = "0." + strings.Repeat("0", -decpt) + digits
	} else if decpt >= len(digits) {
		out = digits + strings.Repeat("0", decpt-len(digits)) + ".0"
	} else {
		out = digits[:decpt] + "." + digits[decpt:]
	}
	return neg + out
}
