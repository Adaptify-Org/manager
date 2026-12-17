package jsonx

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Unmarshal parses like Python json.loads(str): ints stay ints (int64, or *big.Int beyond that), numbers with a
// fraction or exponent are float64, NaN/Infinity/-Infinity are accepted, duplicate keys keep the first position
// and the last value, control characters inside strings are errors, only space/\t/\n/\r are whitespace, a leading
// BOM is an error, and trailing non-space data is an error. Lone \uD800-\uDFFF escapes are kept as WTF-8.
func Unmarshal(text string) (any, error) {
	p := &parser{s: text}
	if strings.HasPrefix(text, "\ufeff") {
		return nil, p.errAt("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	p.ws()
	v, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.ws()
	if p.i != len(p.s) {
		return nil, p.err("Extra data")
	}
	return v, nil
}

// UnmarshalBytes is json.loads(bytes): UTF-8 only, and a UTF-8 BOM is skipped (utf-8-sig), like Python.
func UnmarshalBytes(b []byte) (any, error) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("jsonx: invalid UTF-8")
	}
	return Unmarshal(string(b))
}

// MustUnmarshal panics on bad input.
func MustUnmarshal(text string) any {
	v, err := Unmarshal(text)
	if err != nil {
		panic(err)
	}
	return v
}

type parser struct {
	s string
	i int
}

func (p *parser) err(msg string) error { return p.errAt(msg, p.i) }

func (p *parser) errAt(msg string, pos int) error { return fmt.Errorf("jsonx: %s: char %d", msg, pos) }

func (p *parser) ws() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

// Python 3.12 accepts ~9000-deep nesting and raises RecursionError somewhere below 20000 (stack dependent).
const maxDepth = 10000

func (p *parser) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, p.err("recursion")
	}
	if p.i >= len(p.s) {
		return nil, p.err("Expecting value")
	}
	switch c := p.s[p.i]; {
	case c == '"':
		return p.str()
	case c == '{':
		return p.object(depth)
	case c == '[':
		return p.list(depth)
	case c == 'n' && p.lit("null"):
		return nil, nil
	case c == 't' && p.lit("true"):
		return true, nil
	case c == 'f' && p.lit("false"):
		return false, nil
	case c == 'N' && p.lit("NaN"):
		return math.NaN(), nil
	case c == 'I' && p.lit("Infinity"):
		return math.Inf(1), nil
	case c == '-' && p.i+1 < len(p.s) && p.s[p.i+1] == 'I' && p.lit("-Infinity"):
		return math.Inf(-1), nil
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	}
	return nil, p.err("Expecting value")
}

func (p *parser) lit(w string) bool {
	if len(p.s)-p.i >= len(w) && p.s[p.i:p.i+len(w)] == w {
		p.i += len(w)
		return true
	}
	return false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func (p *parser) number() (any, error) {
	start := p.i
	i := p.i
	if i < len(p.s) && p.s[i] == '-' {
		i++
	}
	if i >= len(p.s) || !isDigit(p.s[i]) {
		return nil, p.err("Expecting value")
	}
	if p.s[i] == '0' {
		i++
	} else {
		for i < len(p.s) && isDigit(p.s[i]) {
			i++
		}
	}
	isFloat := false
	if i+1 < len(p.s) && p.s[i] == '.' && isDigit(p.s[i+1]) {
		isFloat = true
		i++
		for i < len(p.s) && isDigit(p.s[i]) {
			i++
		}
	}
	if i < len(p.s) && (p.s[i] == 'e' || p.s[i] == 'E') {
		j := i + 1
		if j < len(p.s) && (p.s[j] == '+' || p.s[j] == '-') {
			j++
		}
		if j < len(p.s) && isDigit(p.s[j]) {
			for j < len(p.s) && isDigit(p.s[j]) {
				j++
			}
			isFloat = true
			i = j
		}
	}
	p.i = i
	lit := p.s[start:i]
	if isFloat {
		f, err := strconv.ParseFloat(lit, 64)
		if err != nil && !math.IsInf(f, 0) { // range error: Python float("1e999") is inf
			return nil, p.err("bad number")
		}
		return f, nil
	}
	if n, err := strconv.ParseInt(lit, 10, 64); err == nil {
		return n, nil // "-0" parses to 0, as Python int("-0")
	}
	b, ok := new(big.Int).SetString(lit, 10)
	if !ok {
		return nil, p.err("bad number")
	}
	return b, nil
}

func hex4(s string) (rune, bool) {
	if len(s) < 4 {
		return 0, false
	}
	var r rune
	for i := 0; i < 4; i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

func appendWTF8(b []byte, r rune) []byte {
	if r >= 0xD800 && r <= 0xDFFF {
		return append(b, 0xED, byte(0x80|(r>>6)&0x3F), byte(0x80|r&0x3F))
	}
	return utf8.AppendRune(b, r)
}

func (p *parser) str() (any, error) {
	begin := p.i
	p.i++ // opening quote
	var buf []byte
	start := p.i
	for {
		if p.i >= len(p.s) {
			return nil, p.errAt("Unterminated string starting at", begin)
		}
		c := p.s[p.i]
		switch {
		case c == '"':
			if buf == nil {
				s := p.s[start:p.i]
				p.i++
				return s, nil
			}
			buf = append(buf, p.s[start:p.i]...)
			p.i++
			return string(buf), nil
		case c < 0x20:
			return nil, p.err("Invalid control character at")
		case c == '\\':
			buf = append(buf, p.s[start:p.i]...)
			bs := p.i
			p.i++
			if p.i >= len(p.s) {
				return nil, p.errAt("Unterminated string starting at", begin)
			}
			e := p.s[p.i]
			p.i++
			switch e {
			case '"', '\\', '/':
				buf = append(buf, e)
			case 'b':
				buf = append(buf, '\b')
			case 'f':
				buf = append(buf, '\f')
			case 'n':
				buf = append(buf, '\n')
			case 'r':
				buf = append(buf, '\r')
			case 't':
				buf = append(buf, '\t')
			case 'u':
				r, ok := hex4(p.s[p.i:])
				// C scanstring: four characters must follow the u *before* the end of the input (end >= len fails)
				if !ok || p.i+4 >= len(p.s) {
					return nil, p.errAt("Invalid \\uXXXX escape", p.i-1)
				}
				p.i += 4
				if r >= 0xD800 && r <= 0xDBFF && p.i+6 < len(p.s) && p.s[p.i] == '\\' && p.s[p.i+1] == 'u' {
					if r2, ok := hex4(p.s[p.i+2:]); ok && r2 >= 0xDC00 && r2 <= 0xDFFF {
						p.i += 6
						r = 0x10000 + (r-0xD800)<<10 + (r2 - 0xDC00)
					}
				}
				buf = appendWTF8(buf, r)
			default:
				return nil, p.errAt("Invalid \\escape", bs)
			}
			start = p.i
		default:
			p.i++
		}
	}
}

func (p *parser) list(depth int) (any, error) {
	p.i++
	out := []any{}
	p.ws()
	if p.i < len(p.s) && p.s[p.i] == ']' {
		p.i++
		return out, nil
	}
	for {
		p.ws()
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.ws()
		if p.i >= len(p.s) {
			return nil, p.err("Expecting ',' delimiter")
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return out, nil
		default:
			return nil, p.err("Expecting ',' delimiter")
		}
	}
}

func (p *parser) object(depth int) (any, error) {
	p.i++
	o := NewObject()
	p.ws()
	if p.i < len(p.s) && p.s[p.i] == '}' {
		p.i++
		return o, nil
	}
	for {
		p.ws()
		if p.i >= len(p.s) || p.s[p.i] != '"' {
			return nil, p.err("Expecting property name enclosed in double quotes")
		}
		k, err := p.str()
		if err != nil {
			return nil, err
		}
		p.ws()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return nil, p.err("Expecting ':' delimiter")
		}
		p.i++
		p.ws()
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		o.Set(k.(string), v)
		p.ws()
		if p.i >= len(p.s) {
			return nil, p.err("Expecting ',' delimiter")
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return o, nil
		default:
			return nil, p.err("Expecting ',' delimiter")
		}
	}
}

// RawDecode is json.JSONDecoder().raw_decode(text): it parses one value at the start of text (no leading
// whitespace is skipped) and returns it with the byte offset where it ended.
func RawDecode(text string) (any, int, error) {
	p := &parser{s: text}
	v, err := p.value(0)
	if err != nil {
		return nil, 0, err
	}
	return v, p.i, nil
}

// DecodeError is a json.JSONDecodeError carrying Python's full message ("msg: line L column C (char N)").
type DecodeError struct{ Msg string }

func (e *DecodeError) Error() string { return e.Msg }

var decodeErrRe = regexp.MustCompile(`^jsonx: (.*): char (\d+)$`)

// PyDecodeError rewrites a parse error of text into the JSONDecodeError Python's json.loads(text) raises.
func PyDecodeError(err error, text string) error {
	m := decodeErrRe.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	pos, _ := strconv.Atoi(m[2])
	if pos > len(text) {
		pos = len(text)
	}
	chars := len([]rune(text[:pos]))
	line := strings.Count(text[:pos], "\n") + 1
	col := chars + 1
	if i := strings.LastIndex(text[:pos], "\n"); i >= 0 {
		col = len([]rune(text[i+1:pos])) + 1
	}
	return &DecodeError{fmt.Sprintf("%s: line %d column %d (char %d)", m[1], line, col, chars)}
}
