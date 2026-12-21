// Satisfies: S2.7.6. On explicit /update the original process stays the
// sole owner of its PTYs, foreground jobs and emulators. Only the replacement
// UI holds the chat lock. No socket path, terminal recording or input replay.
package cli

import (
	"context"
	"encoding/gob"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
	"golang.org/x/sys/unix"

	"manager/internal/direct"
)

const terminalUICommand = "__partner_tabs_v1"

// Only layout crosses an update. A new UI starts with private tabs, not
// with any pending paste, terminal proposal or grant from the old UI.
type tabLayout struct {
	Index, Height int
	Collapsed     bool
	Scroll        []int
	Normal        []bool
}

func (d *terminalDock) layout() tabLayout {
	l := tabLayout{Index: d.index, Height: d.height, Collapsed: d.collapsed}
	for _, p := range d.tabs {
		l.Scroll = append(l.Scroll, p.scroll)
		l.Normal = append(l.Normal, p.normal)
	}
	return l
}
func (d *terminalDock) restoreTabs(l tabLayout) {
	d.index, d.height, d.collapsed = l.Index, l.Height, l.Collapsed
	d.dragging, d.focus, d.full, d.closing = false, false, false, false
	d.buttons = nil
	d.pasted.Reset()
	for i, p := range d.tabs {
		p.scroll = l.Scroll[i]
		p.normal = i < len(l.Normal) && l.Normal[i]
		p.access = 0
		p.grantID, p.grantModel = "", ""
		p.generation++
	}
}

type tabRequest struct {
	Op                  string
	Index, W, H, Scroll int
	Key                 tcell.Key
	Rune                rune
	Mod                 tcell.ModMask
	Text                string
	Layout              tabLayout
	Digest              string
	Args                []string
}
type tabReply struct {
	Changed, Failed bool
	Layout          tabLayout
	Names           []string
	Exited          uint8
	Cells           []tabCell
	Cursor          bool
	PrimaryScreen   bool // absent on older hosts: preserve application Escape
	X, Y, Scroll    int
}
type tabCell struct {
	X, Y   int
	Rune   rune
	Marks  []rune
	FG, BG tcell.Color
	Attr   tcell.AttrMask
}

func (r *tabReply) SetContent(x, y int, first rune, marks []rune, style tcell.Style) {
	if first == ' ' && len(marks) == 0 && style == tcell.StyleDefault {
		return
	}
	fg, bg, attr := style.Decompose()
	r.Cells = append(r.Cells, tabCell{x, y, first, marks, fg, bg, attr})
}
func (r *tabReply) ShowCursor(x, y int) { r.Cursor = true; r.X, r.Y = x, y }
func (r *tabReply) HideCursor()         { r.Cursor = false }

// One UI goroutine sends requests. The read pump also accepts coalesced
// repaint notifications while the user is idle. No raw PTY bytes go to tcell.
type tabClient struct {
	enc     *gob.Encoder
	replies chan tabReply
	changed chan struct{}
	done    chan struct{}
}

func (c *tabClient) call(q tabRequest) tabReply {
	if c.enc.Encode(q) == nil {
		if r, ok := <-c.replies; ok {
			return r
		}
	}
	return tabReply{Failed: true}
}
func (c *tabClient) read(dec *gob.Decoder) {
	defer close(c.replies)
	for {
		var r tabReply
		if dec.Decode(&r) != nil {
			return
		}
		if r.Changed {
			select {
			case c.changed <- struct{}{}:
			default:
			}
			continue
		}
		select {
		case c.replies <- r:
		case <-c.done:
			return
		}
	}
}
func (p *paneShell) remotePaint(f paneCanvas, left, top, w, h int, focus bool) {
	r := p.remote.call(tabRequest{Op: "paint", Index: p.slot, W: w, H: h, Scroll: p.scroll})
	if r.Failed {
		return
	}
	p.scroll = r.Scroll
	p.remoteAlt = !r.PrimaryScreen
	for _, cell := range r.Cells {
		if cell.X < 0 || cell.X >= w || cell.Y < 0 || cell.Y >= h {
			continue
		}
		st := tcell.StyleDefault.Foreground(cell.FG).Background(cell.BG).Attributes(cell.Attr).Underline(cell.Attr&tcell.AttrUnderline != 0)
		f.SetContent(left+cell.X, top+cell.Y, cell.Rune, cell.Marks, st)
	}
	if focus {
		f.HideCursor()
		if r.Cursor {
			f.ShowCursor(left+r.X, top+r.Y)
		}
	}
}
func (d *terminalDock) syncTabs(r tabReply) {
	for i, p := range d.tabs {
		p.slot = i
		p.finished = r.Exited&(1<<i) != 0
	}
}
func (d *terminalDock) serveTab(q tabRequest) tabReply {
	var r tabReply
	if q.Op == "open" || q.Op == "paint" {
		if q.W < 1 || q.H < 1 || q.W > 4096 || q.H > 4096 || q.W*q.H > 1000000 {
			return tabReply{Failed: true}
		}
	}
	if q.Op == "open" {
		if len(d.tabs) >= 6 {
			return tabReply{Failed: true}
		}
		p, err := startPaneShell(q.W, q.H, d.changed, d.shellDir)
		if err != nil {
			return tabReply{Failed: true}
		}
		d.tabs = append(d.tabs, p)
		d.index = len(d.tabs) - 1
		r.Names = []string{p.name}
	} else if q.Op != "status" {
		if q.Index < 0 || q.Index >= len(d.tabs) {
			return tabReply{Failed: true}
		}
		p := d.tabs[q.Index]
		switch q.Op {
		case "paint":
			p.scroll = max(0, q.Scroll)
			p.paint(&r, 0, 0, q.W, q.H, true)
			r.Scroll = p.scroll
			r.PrimaryScreen = !p.altScreen()
		case "key":
			p.key(tcell.NewEventKey(q.Key, q.Rune, q.Mod))
		case "paste":
			p.paste(q.Text)
		case "close":
			p.stop()
			d.tabs = append(d.tabs[:q.Index], d.tabs[q.Index+1:]...)
			d.index = max(0, min(d.index, len(d.tabs)-1))
		default:
			return tabReply{Failed: true}
		}
	}
	for i, p := range d.tabs {
		if p.exited() {
			r.Exited |= 1 << i
		}
	}
	return r
}

// FD 3 is inherited only by the verified replacement Manager. Mark it
// close-on-exec before opening a session or running any external tools.
func runTabUI(args []string) error {
	unix.CloseOnExec(3)
	if typ, err := unix.GetsockoptInt(3, unix.SOL_SOCKET, unix.SO_TYPE); err != nil || typ != unix.SOCK_STREAM || len(args) < 3 || args[0] != "--resume" {
		return errReload
	}
	socket := os.NewFile(3, "live terminals")
	defer socket.Close()
	c := &tabClient{enc: gob.NewEncoder(socket), replies: make(chan tabReply), changed: make(chan struct{}, 1), done: make(chan struct{})}
	defer close(c.done)
	go c.read(gob.NewDecoder(socket))
	var dock terminalDock
	window := currentTaskWindow()
	var outline *workOutline
	err := direct.RunUI(args, func(ctx context.Context, session *direct.Chat) error {
		if session.ID != args[1] {
			return errReload
		}
		return harnessScreen(ctx, session, &dock, func(d *harnessView) error {
			if err := d.attachPersonalTask(window); err != nil {
				return err
			}
			outline = d.outline
			r := c.call(tabRequest{Op: "attach", Digest: d.build.hash()})
			if r.Failed || len(r.Names) < 1 || len(r.Names) > 6 || len(r.Layout.Scroll) != len(r.Names) || r.Layout.Index < 0 || r.Layout.Index >= len(r.Names) {
				return errReload
			}
			dock = terminalDock{remote: c, requests: make(chan *terminalRequest), changed: c.changed}
			for _, name := range r.Names {
				dock.tabs = append(dock.tabs, &paneShell{name: name, remote: c, remoteAlt: true})
			}
			dock.restoreTabs(r.Layout)
			dock.syncTabs(r)
			d.releaseNotice = "Updated · terminal tabs kept · access reset to Private"
			d.noticeUntil = time.Now().Add(15 * time.Second)
			return nil
		})
	})
	var next *partnerRestart
	if errors.As(err, &next) {
		if next.build.verify() != nil {
			return errReload
		}
		if c.call(tabRequest{Op: "restart", Digest: next.build.hash(), Args: next.args, Layout: dock.layout()}).Failed {
			return errReload
		}
		return nil
	}
	if err == nil {
		return outline.afterTask()
	}
	return err
}

// Reuse a single shell owner across successive updates. The child may
// request the already pinned launcher only, never choose an executable.
func (d *terminalDock) replaceUI(next *partnerRestart) (*partnerRestart, error) {
	if err := next.build.verify(); err != nil {
		return nil, err
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(pair[0])
	unix.CloseOnExec(pair[1])
	parent := os.NewFile(uintptr(pair[0]), "tabs host")
	child := os.NewFile(uintptr(pair[1]), "tabs UI")
	defer parent.Close()
	cmd := exec.Command(next.build.path, append([]string{terminalUICommand}, next.args[1:]...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{child}
	err = cmd.Start()
	child.Close()
	if err != nil {
		return nil, err
	}
	enc, dec := gob.NewEncoder(parent), gob.NewDecoder(parent)
	requests := make(chan tabRequest)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(requests)
		for {
			var q tabRequest
			if dec.Decode(&q) != nil {
				return
			}
			select {
			case requests <- q:
			case <-done:
				return
			}
		}
	}()
	var again *partnerRestart
	var changed <-chan struct{}
	connected := false
loop:
	for {
		var r tabReply
		select {
		case <-changed:
			// At most one outstanding invalidation, even for a noisy background job.
			changed = nil
			r.Changed = true
		case q, ok := <-requests:
			if !ok {
				break loop
			}
			switch {
			case !connected:
				if q.Op != "attach" || q.Digest != next.build.hash() {
					break loop
				}
				connected = true
				changed = d.changed
				r = d.serveTab(tabRequest{Op: "status"})
				r.Layout = d.layout()
				for _, p := range d.tabs {
					r.Names = append(r.Names, p.name)
				}
			case q.Op == "restart":
				if len(q.Args) < 3 || q.Args[0] != "harness" || q.Args[1] != "--resume" || len(q.Layout.Scroll) != len(d.tabs) || q.Layout.Index < 0 || q.Layout.Index >= max(1, len(d.tabs)) {
					break loop
				}
				b, problem := readPartnerBuild(next.build.path)
				if problem != nil || b.hash() != q.Digest {
					break loop
				}
				d.restoreTabs(q.Layout)
				again = &partnerRestart{build: b, args: q.Args}
			default:
				if q.Op == "status" {
					changed = d.changed
				}
				r = d.serveTab(q)
			}
		}
		if enc.Encode(r) != nil || again != nil {
			break
		}
	}
	parent.Close()
	err = cmd.Wait()
	if err != nil || !connected || again == nil && len(d.tabs) > 0 {
		return nil, errReload
	}
	return again, nil
}

// This runs only after the standalone chat has saved, released its writer
// lock and restored the launch cwd. /quit, unlike /tasks, simply exits.
func (o *workOutline) afterTask() error {
	if o == nil || !o.standalone || (!o.returnTree && o.target == "") {
		return nil
	}
	return browseTasksAt(o.store, o.target, o.fresh, "", o.active)
}

// RunUI returns only after releasing the session lock and restoring the
// physical terminal. Failed replacements resume here with the original tabs.
func runPartner(args []string) error {
	var dock terminalDock
	defer dock.stop()
	var fallback partnerBuild
	for {
		var current partnerBuild
		window := currentTaskWindow()
		var outline *workOutline
		err := direct.RunUI(args, func(ctx context.Context, session *direct.Chat) error {
			return harnessScreen(ctx, session, &dock, func(d *harnessView) error {
				if err := d.attachPersonalTask(window); err != nil {
					return err
				}
				outline = d.outline
				// After RunUI returns, the tab host is back in the launch folder.
				// Derive new tab cwd locally, not from messages from the replacement UI.
				if outline != nil && outline.standalone {
					dir, err := os.Getwd()
					if err != nil {
						return err
					}
					dock.shellDir = dir
				}
				if fallback.path != "" {
					d.build = fallback
					d.releaseNotice = "Update unavailable · terminal tabs kept · Private"
					d.noticeUntil = time.Now().Add(30 * time.Second)
				}
				current = d.build
				return nil
			})
		})
		if err == nil {
			return outline.afterTask()
		}
		var binding *taskBinding
		if errors.As(err, &binding) {
			return binding.run()
		}
		var next *partnerRestart
		if !errors.As(err, &next) {
			return err
		}
		for next != nil {
			if len(dock.tabs) == 0 {
				if err := next.build.verify(); err != nil {
					return err
				}
				path := next.build.path
				return syscall.Exec(path, append([]string{path}, next.args...), os.Environ())
			}
			dock.restoreTabs(dock.layout())
			args = next.args[1:]
			next, err = dock.replaceUI(next)
			if err != nil {
				fallback = current
				break
			}
		}
		if err == nil {
			return nil
		}
	}
}
func (d *terminalDock) openShell(w, h int) (*paneShell, error) {
	if d.remote == nil {
		return startPaneShell(w, h, d.changed, d.shellDir)
	}
	r := d.remote.call(tabRequest{Op: "open", W: w, H: h})
	if r.Failed || len(r.Names) != 1 {
		return nil, errReload
	}
	return &paneShell{remote: d.remote, slot: len(d.tabs), name: r.Names[0]}, nil
}
