package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/creack/pty"
	"github.com/gdamore/tcell/v2"
	"golang.org/x/sys/unix"
)

// A pane owns its own controlling terminal. Neither the chat worker nor the
// model's non-interactive bash tool owns this process or its keystrokes.
type paneShell struct {
	remote              *tabClient
	slot                int
	finished            bool
	mu                  sync.Mutex // protects the emulator, including reads of its cells
	em                  *cvt.Emulator
	master              *os.File
	cmd                 *exec.Cmd
	done                chan struct{}
	name                string
	scroll              int  // UI only
	normal              bool // UI navigation, no keys or paste sent to the PTY
	remoteAlt           bool // reported by the host while painting a handed-off tab
	access              int  // 0 private, 1 ask to read, 2 ask to read or propose
	grantID, grantModel string
	generation          uint64
}

func startPaneShell(w, h int, changed chan<- struct{}, dir string) (*paneShell, error) {
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell, "-i")
	cmd.Dir = dir
	// Don't pass Manager connection secrets or internal control variables to a shell.
	for _, name := range []string{"HOME", "USER", "LOGNAME", "SHELL", "PATH", "LANG", "LC_ALL", "LC_CTYPE", "TMPDIR", "TZ", "SSH_AUTH_SOCK", "XDG_CONFIG_HOME", "ZDOTDIR", "DOCKER_HOST", "DOCKER_CONTEXT"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	if err != nil {
		return nil, err
	}
	p := &paneShell{em: cvt.NewEmulator(w, h), master: master, cmd: cmd, done: make(chan struct{}), name: filepath.Base(shell)}
	p.em.SetScrollbackSize(1500)
	notify := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	// Keep draining terminal replies even if the child has stopped reading. A
	// full input queue must not block rendering, switching tabs or closing it.
	input := make(chan []byte, 64)
	go func() {
		defer close(input)
		buf := make([]byte, 4096)
		for {
			n, err := p.em.Read(buf)
			if err != nil {
				return
			}
			select {
			case input <- append([]byte(nil), buf[:n]...):
			default:
			}
		}
	}()
	go func() {
		for data := range input {
			if _, err := master.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 16384)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				p.mu.Lock()
				_, _ = p.em.Write(buf[:n])
				p.mu.Unlock()
				notify()
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		_ = master.Close()
		_ = p.em.Close()
		close(p.done)
		notify()
	}()
	return p, nil
}

func (p *paneShell) exited() bool {
	if p.remote != nil {
		return p.finished
	}
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}
func (p *paneShell) stop() {
	if p.remote != nil {
		p.remote.call(tabRequest{Op: "close", Index: p.slot})
		return
	}
	if p.exited() {
		return
	}
	// The shell and its foreground job may be in different process groups.
	if group, err := unix.IoctlGetInt(int(p.master.Fd()), unix.TIOCGPGRP); err == nil && group > 1 && group != syscall.Getpgrp() {
		_ = syscall.Kill(-group, syscall.SIGHUP)
	}
	_ = p.cmd.Process.Signal(syscall.SIGHUP)
	_ = p.master.Close()
	select {
	case <-p.done:
	case <-time.After(300 * time.Millisecond):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func (p *paneShell) resize(w, h int) {
	if w == p.em.Width() && h == p.em.Height() {
		return
	}
	p.em.Resize(w, h)
	if !p.exited() {
		_ = pty.Setsize(p.master, &pty.Winsize{Cols: uint16(w), Rows: uint16(h)})
	}
}

var paneKeys = map[tcell.Key]rune{
	tcell.KeyUp: uv.KeyUp, tcell.KeyDown: uv.KeyDown, tcell.KeyLeft: uv.KeyLeft, tcell.KeyRight: uv.KeyRight,
	tcell.KeyHome: uv.KeyHome, tcell.KeyEnd: uv.KeyEnd, tcell.KeyDelete: uv.KeyDelete, tcell.KeyInsert: uv.KeyInsert,
	tcell.KeyPgUp: uv.KeyPgUp, tcell.KeyPgDn: uv.KeyPgDown, tcell.KeyBacktab: uv.KeyTab,
}

func (p *paneShell) paste(s string) {
	if p.remote != nil {
		p.remote.call(tabRequest{Op: "paste", Index: p.slot, Text: s})
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.em.Paste(s)
}
func (p *paneShell) altScreen() bool {
	if p.remote != nil {
		return p.remoteAlt
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.em.IsAltScreen()
}

func (p *paneShell) key(k *tcell.EventKey) {
	if p.remote != nil {
		p.scroll = 0
		p.remote.call(tabRequest{Op: "key", Index: p.slot, Key: k.Key(), Rune: k.Rune(), Mod: k.Modifiers()})
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scroll = 0
	key := k.Key()
	var prefix string
	if k.Modifiers()&tcell.ModAlt != 0 {
		prefix = "\x1b"
	}
	switch {
	case key == tcell.KeyRune:
		p.em.SendText(prefix + string(k.Rune()))
	case key >= 0 && key < 32 || key == tcell.KeyBackspace2:
		p.em.SendText(prefix + string(rune(key)))
	default:
		code, ok := paneKeys[key]
		if key >= tcell.KeyF1 && key <= tcell.KeyF12 {
			code, ok = uv.KeyF1+rune(key-tcell.KeyF1), true
		}
		if !ok {
			return
		}
		var mod uv.KeyMod
		if key == tcell.KeyBacktab || k.Modifiers()&tcell.ModShift != 0 {
			mod |= uv.ModShift
		}
		if k.Modifiers()&tcell.ModCtrl != 0 {
			mod |= uv.ModCtrl
		}
		if prefix != "" {
			mod |= uv.ModAlt
		}
		p.em.SendKey(uv.KeyPressEvent{Code: code, Mod: mod})
	}
}

func paneStyle(s uv.Style) tcell.Style {
	st := tcell.StyleDefault
	if s.Fg != nil {
		st = st.Foreground(tcell.FromImageColor(s.Fg))
	}
	if s.Bg != nil {
		st = st.Background(tcell.FromImageColor(s.Bg))
	}
	return st.Bold(s.Attrs&uv.AttrBold != 0).Dim(s.Attrs&uv.AttrFaint != 0).Italic(s.Attrs&uv.AttrItalic != 0).Reverse(s.Attrs&uv.AttrReverse != 0).Underline(s.Underline != 0).StrikeThrough(s.Attrs&uv.AttrStrikethrough != 0)
}

type paneCanvas interface {
	SetContent(int, int, rune, []rune, tcell.Style)
	ShowCursor(int, int)
	HideCursor()
}

// Draw parsed cells only: child OSC sequences never reach the host terminal.
func (p *paneShell) paint(f paneCanvas, left, top, w, h int, focus bool) {
	if p.remote != nil {
		p.remotePaint(f, left, top, w, h, focus)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resize(w, h)
	p.scroll = min(p.scroll, p.em.ScrollbackLen())
	if p.em.IsAltScreen() {
		p.scroll = 0
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; {
			var cell *uv.Cell
			if y < p.scroll {
				cell = p.em.ScrollbackCellAt(x, p.em.ScrollbackLen()+y-p.scroll)
			} else {
				cell = p.em.CellAt(x, y-p.scroll)
			}
			if cell == nil || cell.Width < 1 {
				x++
				continue
			}
			runes := []rune(cell.Content)
			if len(runes) == 0 || cell.Style.Attrs&uv.AttrConceal != 0 {
				runes = []rune{' '}
			}
			if x+cell.Width <= w {
				f.SetContent(left+x, top+y, runes[0], runes[1:], paneStyle(cell.Style))
			}
			x += cell.Width
		}
	}
	if focus {
		f.HideCursor()
		if !p.exited() && !p.em.CursorHidden() && p.scroll == 0 {
			pos := p.em.CursorPosition()
			f.ShowCursor(left+pos.X, top+pos.Y)
		}
	}
}
