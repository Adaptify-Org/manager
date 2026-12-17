// Package textutil holds Python str semantics the runtime relies on: lengths and slices in code points (a lone
// UTF-16 surrogate held as WTF-8 counts as one), str.strip, str.title, and agent.truncate_middle.
package textutil

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// width is the byte width of the code point starting at s[i] (a WTF-8 surrogate is 3 bytes, an invalid byte 1).
func width(s string, i int) int {
	if s[i] == 0xED && i+2 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2]&0xC0 == 0x80 {
		return 3
	}
	_, w := utf8.DecodeRuneInString(s[i:])
	return w
}

// Len is len(s) in code points.
func Len(s string) int {
	n := 0
	for i := 0; i < len(s); n++ {
		i += width(s, i)
	}
	return n
}

// Prefix is s[:n] in code points (n >= 0).
func Prefix(s string, n int) string {
	i := 0
	for ; n > 0 && i < len(s); n-- {
		i += width(s, i)
	}
	return s[:i]
}

// Suffix is s[-n:] in code points (n >= 1; n beyond the length gives s).
func Suffix(s string, n int) string {
	i := len(s)
	for ; n > 0 && i > 0; n-- {
		i--
		// step back over continuation bytes to the start of the code point
		for i > 0 && s[i]&0xC0 == 0x80 {
			i--
		}
		// a WTF-8 surrogate triple is ED A0..BF xx: i already points at ED; nothing more to do
	}
	return s[i:]
}

// TruncateMiddle is agent.truncate_middle. An empty fullPath means None.
func TruncateMiddle(text string, limit int, fullPath string) string {
	n := Len(text)
	if limit <= 0 || n <= limit {
		return text
	}
	head := limit / 2
	tail := limit - head
	removed := n - head - tail
	where := ""
	if fullPath != "" {
		where = "; full output: " + fullPath
	}
	return Prefix(text, head) + fmt.Sprintf("\n…[%d chars truncated%s]…\n", removed, where) + Suffix(text, tail)
}

// IsSpace is Python str.isspace for one character: unicode.IsSpace plus U+001C..U+001F.
func IsSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// Strip is Python str.strip().
func Strip(s string) string { return strings.TrimFunc(s, IsSpace) }

// Title is Python str.title() for the common cases: the first cased letter of each run of cased letters is
// upper-cased (U+00DF becomes "Ss"), the rest lower-cased (a final capital sigma becomes U+03C2).
func Title(s string) string {
	rs := []rune(s)
	cased := func(r rune) bool { return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) }
	var b strings.Builder
	prev := false
	for i, r := range rs {
		c := cased(r)
		switch {
		case !c:
			b.WriteRune(r)
		case prev && r == 0x3A3 && (i+1 >= len(rs) || !cased(rs[i+1])):
			b.WriteRune(0x3C2)
		case prev:
			b.WriteRune(unicode.ToLower(r))
		case r == 0xDF:
			b.WriteString("Ss")
		default:
			b.WriteRune(unicode.ToUpper(r))
		}
		prev = c
	}
	return b.String()
}
