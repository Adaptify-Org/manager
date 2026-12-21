// Satisfies: S2.7.6.
package cli

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// Snapshot the delivery queue separately from the sentences still being
// composed. One batch becomes one message, regardless of how many Enters.
type queuePreview struct {
	waiting  int
	grouping bool
	rows     []string
	hidden   bool
}

func (d *harnessView) previewQueue(width, limit int) queuePreview {
	parts := d.batch.parts
	queued, total := d.session.QueuePreview(limit)
	q := queuePreview{waiting: total, grouping: len(parts) > 0, hidden: total > len(queued)}
	if q.grouping {
		// Only the newest lines can fit. Do not copy a long batch on each frame.
		if len(parts) > limit {
			q.hidden = true
			parts = parts[len(parts)-limit:]
		}
		queued = append(queued, strings.Join(parts, "\n"))
	}
	// Use a single rail for the group. Bullets separate distinct messages;
	// a plus marks the group still accepting sentences behind older messages.
	for i := len(queued) - 1; i >= 0; i-- {
		room := limit - len(q.rows)
		if room == 0 {
			q.hidden = true
			break
		}
		prefix, indent := "", ""
		if total > 1 || total > 0 && q.grouping {
			prefix, indent = "• ", "  "
			if q.grouping && i == len(queued)-1 {
				prefix = "+ "
			}
		}
		body := strings.ReplaceAll(strings.TrimSpace(queued[i]), "\t", "  ")
		lines := wrapCenter(body, width-3-len(indent))
		if len(lines) > room {
			lines = lines[len(lines)-room:]
			q.hidden = true
		}
		for j := range lines {
			if j == 0 {
				lines[j] = prefix + lines[j]
			} else {
				lines[j] = indent + lines[j]
			}
		}
		q.rows = append(lines, q.rows...)
	}
	return q
}

// Draw upwards from the input, without taking space from the dock. On very
// short terminals use one line so the current reply is still readable.
func (ch *centerChat) drawQueue(s tcell.Screen, accent tcell.Style, x, width, bottom int) int {
	d := ch.direct
	if len(d.commands) > 0 {
		line(s, x, bottom, width, accent, d.commandPreview())
		bottom--
		if bottom < 5 {
			return bottom
		}
	}
	budget := min(4, max(1, bottom-5))
	previewWidth := width
	if budget == 1 {
		previewWidth -= 6 // "Queued · " instead of the three-column rail
	}
	q := d.previewQueue(previewWidth, max(1, budget-1))
	if len(q.rows) == 0 {
		return bottom
	}
	normal := tcell.StyleDefault
	if budget == 1 {
		line(s, x, bottom, width, accent, "Queued")
		line(s, x+7, bottom, width-7, normal, "· "+q.rows[0])
		return bottom - 1
	}
	header := "╭─ Queued"
	if q.waiting > 0 {
		header += fmt.Sprintf(" · %d waiting", q.waiting)
	}
	if q.grouping {
		header += " · grouping"
		if n := len(d.batch.parts); n > 1 && q.waiting == 0 {
			header += fmt.Sprintf(" %d parts", n)
		}
	}
	if q.hidden {
		header += " · …"
	}
	top := bottom - len(q.rows)
	line(s, x, top, width, accent, header)
	for i, text := range q.rows {
		rail := '│'
		if i == len(q.rows)-1 {
			rail = '╰'
		}
		s.SetContent(x, top+i+1, rail, nil, accent)
		line(s, x+3, top+i+1, width-3, normal, text)
	}
	return top - 1
}
