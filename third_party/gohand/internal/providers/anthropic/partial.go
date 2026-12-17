package anthropic

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// partialJSON is jiter.from_json(buf, partial_mode=True) as the SDK uses it for streamed tool input: a document cut
// short parses to what is complete (an unfinished string, number or literal and a key without a value are dropped,
// open containers are closed); text after a finished top-level value is ignored.
func partialJSON(s string) (any, error) {
	p := &partial{s: s}
	p.ws()
	if p.i >= len(s) {
		return nil, p.fail("EOF while parsing a value")
	}
	v, st := p.value()
	switch st {
	case pOK:
		return v, nil
	case pCut:
		return nil, p.fail("EOF while parsing a value")
	}
	return nil, p.perr
}

const (
	pOK = iota
	pCut
	pErr
)

type partial struct {
	s    string
	i    int
	perr error
}

func (p *partial) fail(msg string) error {
	line, col := 1, 0
	for _, r := range p.s[:min(p.i, len(p.s))] {
		if r == '\n' {
			line++
			col = 0
		} else {
			col++
		}
	}
	return errors.New(fmt.Sprintf("%s at line %d column %d", msg, line, col))
}

func (p *partial) err(msg string) int { p.perr = p.fail(msg); return pErr }

func (p *partial) ws() {
	for p.i < len(p.s) && strings.IndexByte(" \t\n\r", p.s[p.i]) >= 0 {
		p.i++
	}
}

var numPrefix = regexp.MustCompile(`^-?(0|[1-9][0-9]*)?(\.[0-9]*)?([eE][+-]?[0-9]*)?$`)

func (p *partial) value() (any, int) {
	c := p.s[p.i]
	switch {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		return p.str()
	case c == '-' || c >= '0' && c <= '9':
		j := p.i
		for j < len(p.s) && strings.IndexByte("0123456789+-.eE", p.s[j]) >= 0 {
			j++
		}
		tok := p.s[p.i:j]
		if v, err := jsonx.Unmarshal(tok); err == nil {
			p.i = j
			return v, pOK
		}
		if j == len(p.s) && numPrefix.MatchString(tok) {
			p.i = j
			return nil, pCut
		}
		if strings.HasPrefix(p.s[p.i:], "-Infinity") {
			p.i += 9
			return jsonx.MustUnmarshal("-Infinity"), pOK
		}
		if rest := p.s[p.i:]; len(rest) < len("-Infinity") && strings.HasPrefix("-Infinity", rest) {
			p.i = len(p.s)
			return nil, pCut
		}
		p.i = j
		return nil, p.err("invalid number")
	}
	for _, lit := range []string{"true", "false", "null", "NaN", "Infinity"} {
		if strings.HasPrefix(p.s[p.i:], lit) {
			p.i += len(lit)
			return jsonx.MustUnmarshal(lit), pOK
		}
		if rest := p.s[p.i:]; len(rest) < len(lit) && strings.HasPrefix(lit, rest) {
			p.i = len(p.s)
			return nil, pCut
		}
	}
	return nil, p.err("expected value")
}

func (p *partial) str() (any, int) {
	j := p.i + 1
	for j < len(p.s) {
		switch c := p.s[j]; {
		case c == '"':
			v, err := jsonx.Unmarshal(p.s[p.i : j+1])
			if err != nil {
				p.i = j
				return nil, p.err("invalid escape")
			}
			p.i = j + 1
			return v, pOK
		case c < 0x20:
			p.i = j
			return nil, p.err("control character (\\u0000-\\u001F) found while parsing a string")
		case c == '\\':
			if j+1 < len(p.s) && strings.IndexByte("\"\\/bfnrtu", p.s[j+1]) < 0 {
				p.i = j
				return nil, p.err("invalid escape")
			}
			j += 2
		default:
			j++
		}
	}
	p.i = len(p.s)
	return nil, pCut
}

func (p *partial) object() (any, int) {
	obj := jsonx.NewObject()
	p.i++
	for {
		p.ws()
		if p.i >= len(p.s) {
			return obj, pOK
		}
		if p.s[p.i] == '}' {
			p.i++
			return obj, pOK
		}
		if p.s[p.i] != '"' {
			return nil, p.err("key must be a string")
		}
		k, st := p.str()
		if st == pErr {
			return nil, st
		}
		if st == pCut {
			return obj, pOK
		}
		p.ws()
		if p.i >= len(p.s) {
			return obj, pOK
		}
		if p.s[p.i] != ':' {
			return nil, p.err("expected `:`")
		}
		p.i++
		p.ws()
		if p.i >= len(p.s) {
			return obj, pOK
		}
		v, st := p.value()
		if st == pErr {
			return nil, st
		}
		if st == pOK {
			obj.Set(k.(string), v)
		}
		p.ws()
		if p.i >= len(p.s) {
			return obj, pOK
		}
		switch p.s[p.i] {
		case ',':
			p.i++
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == '}' {
				return nil, p.err("trailing comma")
			}
		case '}':
			p.i++
			return obj, pOK
		default:
			return obj, pOK
		}
	}
}

func (p *partial) array() (any, int) {
	arr := []any{}
	p.i++
	for {
		p.ws()
		if p.i >= len(p.s) {
			return arr, pOK
		}
		if p.s[p.i] == ']' {
			p.i++
			return arr, pOK
		}
		v, st := p.value()
		if st == pErr {
			return nil, st
		}
		if st == pOK {
			arr = append(arr, v)
		}
		p.ws()
		if p.i >= len(p.s) {
			return arr, pOK
		}
		switch p.s[p.i] {
		case ',':
			p.i++
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ']' {
				return nil, p.err("trailing comma")
			}
		case ']':
			p.i++
			return arr, pOK
		default:
			return arr, pOK
		}
	}
}
