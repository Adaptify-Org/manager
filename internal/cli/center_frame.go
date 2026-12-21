package cli

import (
	"slices"

	"github.com/gdamore/tcell/v2"
)

// Clearing tcell then repainting marks every nonblank cell dirty, including
// the entire transcript on each keystroke. Compose off screen and only write
// changed cells to the real screen. The frame also stays frozen while selecting.
type terminalFrame struct {
	tcell.Screen
	cells            tcell.CellBuffer
	viewHeight       int
	cursorX, cursorY int
}

func (f *terminalFrame) Size() (int, int) {
	w, h := f.Screen.Size()
	if f.viewHeight > 0 {
		h = min(h, f.viewHeight)
	}
	return w, h
}
func (f *terminalFrame) Clear() {
	w, h := f.Screen.Size()
	f.cells.Resize(w, h)
	f.cells.Fill(' ', tcell.StyleDefault)
}
func (f *terminalFrame) SetContent(x, y int, r rune, comb []rune, st tcell.Style) {
	f.cells.SetContent(x, y, r, comb, st)
}
func (f *terminalFrame) GetContent(x, y int) (rune, []rune, tcell.Style, int) {
	return f.cells.GetContent(x, y)
}
func (f *terminalFrame) ShowCursor(x, y int) { f.cursorX, f.cursorY = x, y }
func (f *terminalFrame) HideCursor()         { f.ShowCursor(-1, -1) }
func (f *terminalFrame) Show()               {} // flush after navigation and selection overlays
func (f *terminalFrame) flush(m *pointerState) {
	w, h := f.cells.Size()
	for y := 0; y < h; y++ {
		for x := 0; x < w; {
			r, comb, style, n := f.GetContent(x, y)
			if m.selected(x, y, n) {
				style = style.Reverse(true).Underline(true)
			}
			old, marks, attr, _ := f.Screen.GetContent(x, y)
			if old != r || attr != style || !slices.Equal(comb, marks) {
				f.Screen.SetContent(x, y, r, comb, style)
			}
			x += n
		}
	}
	f.Screen.ShowCursor(f.cursorX, f.cursorY)
	f.Screen.Show()
}
