package direct

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const shellOutputLimit = 64 << 10
const shellHead = shellOutputLimit / 2

// shellOutput drains combined stdout/stderr even after the preview fills.
// Keep the start and rotate the second half so the final diagnostic survives
// without buffering a whole log or shifting bytes on every small write.
// Satisfies: S2.7.6.
type shellOutput struct {
	data  []byte
	next  int // next position in the circular suffix
	total int64
}

func (w *shellOutput) Write(p []byte) (int, error) {
	n := len(p)
	w.total += int64(n)
	if room := shellOutputLimit - len(w.data); room > 0 {
		k := min(room, n)
		w.data = append(w.data, p[:k]...)
		p = p[k:]
	}
	if len(p) == 0 {
		return n, nil
	}
	tail := w.data[shellHead:]
	if len(p) >= len(tail) {
		copy(tail, p[len(p)-len(tail):])
		w.next = 0
	} else {
		k := copy(tail[w.next:], p)
		copy(tail, p[k:])
		w.next = (w.next + len(p)) % len(tail)
	}
	return n, nil
}

func (w *shellOutput) preview() string {
	if w.total <= shellOutputLimit {
		// A three-byte replacement rune could double the preview size.
		return strings.ToValidUTF8(string(w.data), "?")
	}
	// Reserve space for the marker including a 19-digit byte count. Avoid
	// manufacturing replacement characters by cutting a valid UTF-8 rune.
	end := shellHead - 64
	for end > 0 && !utf8.RuneStart(w.data[end]) {
		end--
	}
	tail := slices.Concat(w.data[shellHead+w.next:], w.data[shellHead:shellHead+w.next])
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	omitted := w.total - int64(end+len(tail))
	return strings.ToValidUTF8(string(w.data[:end]), "?") + fmt.Sprintf("\n[output truncated] %d bytes omitted\n", omitted) + strings.ToValidUTF8(string(tail), "?")
}
