package shellenv

import (
	"errors"

	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// FnMatchCase is Python 3.12 fnmatch.fnmatchcase. It ports fnmatch.translate (including its range-chunk merging) and
// the sre_parse character-set grammar the generated regex goes through, so quirks such as "[a-c-e]" or an IndexError
// on "[c-b-a]" match. An error stands for the exception Python would raise (re.error / IndexError).
func FnMatchCase(name, pat string) (bool, error) {
	toks, err := translate(pyx.DecodeCodePoints(pat))
	if err != nil {
		return false, err
	}
	return match(toks, pyx.DecodeCodePoints(name)), nil
}

type tokKind int

const (
	tLit tokKind = iota
	tAny
	tStar
	tSet
	tNever
)

type tok struct {
	kind   tokKind
	r      rune
	negate bool
	rng    [][2]rune
}

func translate(pat []rune) ([]tok, error) {
	var res []tok
	n := len(pat)
	i := 0
	for i < n {
		c := pat[i]
		i++
		switch c {
		case '*':
			if len(res) == 0 || res[len(res)-1].kind != tStar {
				res = append(res, tok{kind: tStar})
			}
		case '?':
			res = append(res, tok{kind: tAny})
		case '[':
			j := i
			if j < n && pat[j] == '!' {
				j++
			}
			if j < n && pat[j] == ']' {
				j++
			}
			for j < n && pat[j] != ']' {
				j++
			}
			if j >= n {
				res = append(res, tok{kind: tLit, r: '['})
				continue
			}
			stuff, err := buildStuff(pat, i, j)
			if err != nil {
				return nil, err
			}
			i = j + 1
			switch {
			case len(stuff) == 0:
				res = append(res, tok{kind: tNever})
			case len(stuff) == 1 && stuff[0] == '!':
				res = append(res, tok{kind: tAny})
			default:
				if stuff[0] == '!' {
					stuff = append([]rune{'^'}, stuff[1:]...)
				} else if stuff[0] == '^' || stuff[0] == '[' {
					stuff = append([]rune{'\\'}, stuff...)
				}
				t, err := parseSet(append(stuff, ']'))
				if err != nil {
					return nil, err
				}
				res = append(res, t)
			}
		default:
			res = append(res, tok{kind: tLit, r: c})
		}
	}
	return res, nil
}

func hasRune(s []rune, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}

func findRune(pat []rune, r rune, from, to int) int {
	for k := from; k < to; k++ {
		if pat[k] == r {
			return k
		}
	}
	return -1
}

func escapeRunes(s []rune, hyphen bool) []rune {
	var out []rune
	for _, c := range s {
		if c == '\\' || (hyphen && c == '-') {
			out = append(out, '\\')
		}
		out = append(out, c)
	}
	return out
}

// buildStuff mirrors the body of the '[' branch of fnmatch.translate for pat[i:j].
func buildStuff(pat []rune, i, j int) ([]rune, error) {
	stuff := pat[i:j]
	var out []rune
	if !hasRune(stuff, '-') {
		out = escapeRunes(stuff, false)
	} else {
		var chunks [][]rune
		k := i + 1
		if pat[i] == '!' {
			k = i + 2
		}
		for {
			k = findRune(pat, '-', k, j)
			if k < 0 {
				break
			}
			chunks = append(chunks, append([]rune(nil), pat[i:k]...))
			i = k + 1
			k += 3
		}
		chunk := pat[i:j]
		if len(chunk) > 0 {
			chunks = append(chunks, append([]rune(nil), chunk...))
		} else {
			last := len(chunks) - 1
			chunks[last] = append(chunks[last], '-')
		}
		for k := len(chunks) - 1; k > 0; k-- {
			if len(chunks[k-1]) == 0 || len(chunks[k]) == 0 {
				return nil, errors.New("IndexError: string index out of range")
			}
			if chunks[k-1][len(chunks[k-1])-1] > chunks[k][0] {
				merged := append(append([]rune(nil), chunks[k-1][:len(chunks[k-1])-1]...), chunks[k][1:]...)
				chunks[k-1] = merged
				chunks = append(chunks[:k], chunks[k+1:]...)
			}
		}
		for ci, ch := range chunks {
			if ci > 0 {
				out = append(out, '-')
			}
			out = append(out, escapeRunes(ch, true)...)
		}
	}
	var esc []rune
	for _, c := range out {
		if c == '&' || c == '~' || c == '|' {
			esc = append(esc, '\\')
		}
		esc = append(esc, c)
	}
	return esc, nil
}

// parseSet interprets stuff as the inside of a Python regex character class (sre_parse, 3.12).
func parseSet(s []rune) (tok, error) {
	t := tok{kind: tSet}
	p := 0
	if p < len(s) && s[p] == '^' {
		t.negate = true
		p++
	}
	get := func() (rune, bool, bool) { // rune, escaped, ok
		if p >= len(s) {
			return 0, false, false
		}
		c := s[p]
		p++
		if c == '\\' {
			if p >= len(s) {
				return 0, false, false
			}
			e := s[p]
			p++
			return e, true, true
		}
		return c, false, true
	}
	unterminated := errors.New("re.error: unterminated character set")
	n := 0
	for {
		if p >= len(s) {
			return t, unterminated
		}
		if s[p] == ']' && n > 0 {
			break
		}
		c1, _, ok := get()
		if !ok {
			return t, unterminated
		}
		if p < len(s) && s[p] == '-' {
			p++
			if p >= len(s) {
				return t, unterminated
			}
			if s[p] == ']' {
				t.rng = append(t.rng, [2]rune{c1, c1}, [2]rune{'-', '-'})
				break
			}
			c2, _, ok := get()
			if !ok {
				return t, unterminated
			}
			if c2 < c1 {
				return t, errors.New("re.error: bad character range")
			}
			t.rng = append(t.rng, [2]rune{c1, c2})
		} else {
			t.rng = append(t.rng, [2]rune{c1, c1})
		}
		n++
	}
	return t, nil
}

func (t tok) matches(r rune) bool {
	switch t.kind {
	case tLit:
		return r == t.r
	case tAny:
		return true
	case tSet:
		in := false
		for _, g := range t.rng {
			if r >= g[0] && r <= g[1] {
				in = true
				break
			}
		}
		return in != t.negate
	}
	return false
}

func match(toks []tok, name []rune) bool {
	memo := map[[2]int]bool{}
	var rec func(ti, ni int) bool
	rec = func(ti, ni int) bool {
		if ti == len(toks) {
			return ni == len(name)
		}
		key := [2]int{ti, ni}
		if v, ok := memo[key]; ok {
			return v
		}
		var res bool
		if toks[ti].kind == tStar {
			for k := ni; k <= len(name) && !res; k++ {
				res = rec(ti+1, k)
			}
		} else if ni < len(name) {
			res = toks[ti].matches(name[ni]) && rec(ti+1, ni+1)
		}
		memo[key] = res
		return res
	}
	return rec(0, 0)
}
