# Terminal rendering: width and redraws

Related: github.com/rivo/uniseg

For wide characters, measure grapheme clusters in terminal cells, not bytes or runes. Check the right edge with a combining accent and a double-width glyph. Treat a resize as a new layout, not a crop of the old one.

For slow redraws, measure layout separately from painting. Reflowing a whole transcript on each keystroke is avoidable when only the composer changed. Compare the same conversation at a fixed width before and after the edit.
