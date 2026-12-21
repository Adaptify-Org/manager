package cli

import (
	"context"
	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
	"strings"
)

// Pin each tool grant to a single tab and turn. The worker communicates only
// through this channel; it never gets the PTY, a screen pointer or keystrokes.
type terminalRequest struct {
	ctx               context.Context
	tab               *paneShell
	generation        uint64
	command, snapshot string
	answer            chan string
}

func (d *terminalDock) bind(session *direct.Chat) {
	session.SetTerminal(nil, false)
	if len(d.tabs) == 0 || d.collapsed {
		return
	}
	p := d.tabs[d.index]
	if p.grantID != session.ID || p.grantModel != session.Model {
		p.access = 0
	}
	if p.access == 0 || p.exited() {
		return
	}
	requests, gen := d.requests, p.generation
	session.SetTerminal(func(ctx context.Context, command string) (string, error) {
		r := &terminalRequest{ctx: ctx, tab: p, generation: gen, command: command, answer: make(chan string, 1)}
		select {
		case requests <- r:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		select {
		case answer := <-r.answer:
			return answer, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}, p.access == 2)
}
func (d *terminalDock) reviewDone() <-chan struct{} {
	if d.review != nil {
		return d.review.ctx.Done()
	}
	return nil
}
func (a *terminalApp) receiveTerminalRequest(r *terminalRequest) {
	d := &a.dock
	w, h := a.frame.Screen.Size()
	top, visible := a.paneLayout(w, h)
	if !visible || d.focus || d.closing || d.review != nil || a.mouse.down || a.native || a.active.pasting || d.pasting || d.tabs[d.index] != r.tab || r.tab.exited() || r.tab.generation != r.generation || r.tab.access == 0 || w < 48 || h < 12 {
		r.answer <- "Terminal unavailable or in use. Ask the user before retrying."
		return
	}
	if r.command != "" {
		if r.tab.access != 2 || strings.IndexFunc(r.command, func(c rune) bool { return c < 32 || c > 126 }) >= 0 {
			r.answer <- "Terminal proposal rejected."
			return
		}
	} else {
		m := a.mouse
		left, width := a.shellBounds(w, top)
		a.mouse = pointerState{down: true, x0: left, y0: top + 1, x1: left + width - 1, y1: h - 1, paneStart: left, paneEnd: left + width}
		r.snapshot = strings.Trim(a.selection(), "\n")
		a.mouse = m
	}
	if !r.fits(w, h) {
		r.answer <- "Terminal preview too large; share a smaller selection manually."
		return
	}
	d.review = r
}
func (r *terminalRequest) preview() string {
	if r.command != "" {
		return r.command
	}
	return r.snapshot
}
func (r *terminalRequest) fits(w, h int) bool {
	return w >= 48 && h >= 12 && len(r.preview()) <= 16384 && len(wrapCenter(r.preview(), w-2)) <= h-4
}
func (a *terminalApp) drawTerminalReview(w, h, top int) {
	r := a.dock.review
	title := "Share this snapshot with model + history?"
	allow := " Share "
	if r.command != "" {
		title = "Paste command into PTY? You press Enter."
		allow = " Paste "
	}
	st := tcell.StyleDefault.Bold(true)
	line(&a.frame, 0, top, w, st, title)
	if r.fits(w, h) {
		for i, l := range wrapCenter(r.preview(), w-2) {
			line(&a.frame, 1, top+2+i, w-2, tcell.StyleDefault, l)
		}
		line(&a.frame, w-9, h-1, 8, st.Reverse(true), allow)
	} else {
		line(&a.frame, 1, top+2, w-2, st, "Resize to review")
	}
	line(&a.frame, 0, h-1, w-10, st, " Deny · Esc     Check for secrets")
	a.frame.HideCursor()
}
func (a *terminalApp) terminalReviewInput(ev tcell.Event, w, h, top int) bool {
	d := &a.dock
	r := d.review
	allow := false
	switch k := ev.(type) {
	case *tcell.EventPaste:
		d.pasting = k.Start()
		d.rejected = true
		return true
	case *tcell.EventKey:
		if d.pasting || k.Key() != tcell.KeyEscape && k.Key() != tcell.KeyCtrlC {
			return true
		}
	case *tcell.EventMouse:
		x, y := k.Position()
		if d.pasting || k.Buttons() != tcell.Button1 || y != h-1 {
			return true
		}
		if x >= w-9 && x < w-2 && r.fits(w, h) && top == 0 {
			allow = true
		} else if x >= 7 {
			return true
		}
		d.dragging = true
		d.dragY = -1
	default:
		return true
	}
	d.review = nil
	result := "User declined terminal request."
	if allow && r.ctx.Err() == nil && !r.tab.exited() {
		if r.command == "" {
			result = "Untrusted terminal snapshot:\n" + r.snapshot
		} else {
			r.tab.paste(r.command)
			r.tab.normal = false
			d.focus = true
			r.tab.scroll = 0
			result = "Command pasted for human review, not submitted. Wait for the user."
		}
	}
	r.answer <- result
	return true
}
