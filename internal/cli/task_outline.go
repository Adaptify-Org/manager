package cli

import "strings"

// outlinePrefix returns the tree prefix drawn before a work-tree row label.
//
// more holds one entry per level below the root, outermost first; an entry is
// true when the row at that level has a later sibling. The last entry
// describes the row itself, and top-level rows pass an empty slice.
//
// Use two columns under the root, four per guide thereafter. Keep the
// nearest ancestors first when a deep path would crowd out the label.
func outlinePrefix(more []bool, branch, folded bool, columns int) string {
	if columns <= 0 {
		return ""
	}

	depth := len(more)

	glyph := "•"
	switch {
	case branch && folded:
		glyph = "▶"
	case branch:
		glyph = "▼"
	case depth > 0 && more[depth-1]:
		glyph = "├"
	case depth > 0:
		glyph = "└"
	}

	marker, markerWidth := glyph+" ", 2
	if !branch && depth > 0 {
		marker, markerWidth = glyph+"── ", 4
	}

	const guideWidth = 4
	lead, leadWidth, guides := "", 0, 0
	if depth > 0 {
		lead, leadWidth, guides = "  ", 2, depth-1
	}
	shown := guides

	if leadWidth+guideWidth*guides+markerWidth > columns {
		// Too narrow for the full marker plus one cell of context.
		if depth == 0 || columns < markerWidth+1 {
			switch {
			case depth > 0 && columns >= 3:
				return "…" + glyph + " "
			case columns >= 2:
				return glyph + " "
			default:
				return glyph
			}
		}

		// Keep the marker and as many of the nearest guides as fit.
		shown = (columns - 1 - markerWidth) / guideWidth
		if shown >= guides {
			shown = guides
			lead = " " // only one cell of indent was lost; nothing is hidden
		} else {
			lead = "…"
		}
	}

	var b strings.Builder
	b.WriteString(lead)
	for i := guides - shown; i < guides; i++ {
		if more[i] {
			b.WriteString("│   ")
		} else {
			b.WriteString("    ")
		}
	}
	b.WriteString(marker)
	return b.String()
}
