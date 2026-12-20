package direct

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Preview only. Do not rewrite shell commands, retain logs on disk,
// or change the exit status. On overflow fall back to Manager's ring buffer.
const previewCap = 256 << 10
const previewEdge = 6 << 10
const previewMiddle = 4 << 10

type compactOutput struct {
	raw      []byte
	overflow *shellOutput
}

func (w *compactOutput) Write(p []byte) (int, error) {
	if w.overflow == nil && len(p) <= previewCap-len(w.raw) {
		w.raw = append(w.raw, p...)
		return len(p), nil
	}
	if w.overflow == nil {
		w.overflow = &shellOutput{}
		w.overflow.Write(w.raw)
		w.raw = nil
	}
	return w.overflow.Write(p)
}

func foldLines(raw []byte) []byte {
	var result bytes.Buffer
	for len(raw) > 0 {
		end := bytes.IndexByte(raw, '\n') + 1
		if end == 0 {
			result.Write(raw)
			break
		}
		line := raw[:end]
		count := 1
		raw = raw[end:]
		for bytes.HasPrefix(raw, line) {
			count++
			raw = raw[end:]
		}
		if count >= 4 && (count-1)*len(line) > 48 {
			result.Write(line)
			fmt.Fprintf(&result, "[previous line repeated %d more times]\n", count-1)
		} else {
			for range count {
				result.Write(line)
			}
		}
	}
	return result.Bytes()
}

func excerpt(raw []byte, diagnostics bool) string {
	if len(raw) <= 2*previewEdge+previewMiddle {
		return string(raw)
	}
	start, end := previewEdge, len(raw)-previewEdge
	for !utf8.RuneStart(raw[start]) {
		start--
	}
	for !utf8.RuneStart(raw[end]) {
		end++
	}
	middle := raw[start:end]
	offset := len(middle) / 2
	if diagnostics {
		// Use the first matching line, not a generated summary.
		for pos := 0; pos < len(middle); {
			line, _, _ := bytes.Cut(middle[pos:], []byte{'\n'})
			lower := strings.ToLower(string(line))
			found := false
			for _, word := range []string{"error:", "fatal:", "panic:", "failed:", "--- fail:", "traceback (most recent call last)", "level=error"} {
				if strings.Contains(lower, word) {
					found = true
					break
				}
			}
			if found {
				offset = pos
				break
			}
			pos += len(line) + 1
		}
	}
	lo := max(0, min(offset-previewMiddle/2, len(middle)-previewMiddle))
	hi := lo + previewMiddle
	for lo > 0 && !utf8.RuneStart(middle[lo]) {
		lo--
	}
	for hi < len(middle) && !utf8.RuneStart(middle[hi]) {
		hi++
	}
	gap := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprintf("\n[output truncated] %d bytes omitted\n", n)
	}
	return string(raw[:start]) + gap(lo) + string(middle[lo:hi]) + gap(len(middle)-hi) + string(raw[end:])
}

func (w *compactOutput) preview() string {
	if w.overflow != nil {
		return w.overflow.preview()
	}
	if len(w.raw) <= 2*previewEdge+previewMiddle || !utf8.Valid(w.raw) || bytes.IndexByte(w.raw, 0) >= 0 {
		var out shellOutput
		out.Write(w.raw)
		return out.preview()
	}
	text := excerpt(foldLines(w.raw), true)
	// Near the cutoff, omission markers can cost more than the missing
	// bytes. Keep the text intact and don't spend a session log slot.
	if len(text) >= len(w.raw) {
		return string(w.raw)
	}
	return text
}
