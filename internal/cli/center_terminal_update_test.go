package cli

import (
	"encoding/gob"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestTerminalUpdateLayoutAndPrivacy(t *testing.T) {
	a, p := testTerminal(t)
	a.openTerminal(true)
	d := &a.dock
	other := d.tabs[1]
	p.access, p.scroll, p.grantID, p.grantModel = 2, 7, "old", "model"
	other.scroll, other.access = 3, 1
	other.normal = true
	d.index, d.height, d.collapsed = 1, 14, true
	layout := d.layout()
	d.index, d.height, d.collapsed = 0, 0, false
	p.scroll = 0
	other.normal = false
	d.restoreTabs(layout)
	if p.normal || !other.normal {
		t.Fatal("lost per-tab mode")
	}
	if d.index != 1 || d.height != 14 || !d.collapsed || p.scroll != 7 || other.scroll != 3 || d.tabs[0] != p || d.tabs[1] != other {
		t.Fatal("lost tab state")
	}
	if d.focus || p.access != 0 || p.grantID != "" || p.grantModel != "" || other.access != 0 || p.generation == 0 {
		t.Fatal("restored input or access")
	}
	if a.autoUpdate(time.Now().Add(time.Hour)) {
		t.Fatal("automatic restart with tabs")
	}
	paneType(a, "/quit")
	if a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0)) || p.exited() || other.exited() {
		t.Fatal("quit bypassed terminal protection")
	}
	for _, q := range []tabRequest{{Op: "close", Index: 2}, {Op: "paint", H: -1, W: 10}, {Op: "open", H: 99999, W: 1}, {Op: "unknown"}} {
		if !d.serveTab(q).Failed {
			t.Fatal("invalid request", q)
		}
	}
}

// Exercise the transport using a real PTY but no provider or Manager home.
func TestTerminalUpdateChannel(t *testing.T) {
	a, p := testTerminal(t)
	d := &a.dock
	client, host := net.Pipe()
	defer client.Close()
	defer host.Close()
	c := &tabClient{enc: gob.NewEncoder(client), changed: make(chan struct{}, 1), replies: make(chan tabReply), done: make(chan struct{})}
	defer close(c.done)
	go c.read(gob.NewDecoder(client))
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		enc, dec := gob.NewEncoder(host), gob.NewDecoder(host)
		for {
			var q tabRequest
			if dec.Decode(&q) != nil {
				return
			}
			if enc.Encode(tabReply{Changed: true}) != nil || enc.Encode(d.serveTab(q)) != nil {
				return
			}
		}
	}()
	defer func() { client.Close(); <-stopped }()
	remote := &paneShell{remote: c}
	remote.paste("echo REATTACHED-$$")
	remote.key(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	waitPane(t, p, "REATTACHED-"+strconv.Itoa(p.cmd.Process.Pid))
	f := &a.frame
	f.Clear()
	remote.paint(f, 2, 12, 96, 10, true)
	if f.cursorX < 2 || f.cursorY < 12 || len(c.changed) != 1 {
		t.Fatal("cursor or invalidation lost")
	}
	a.mouse = pointerState{down: true, x0: 2, y0: 12, x1: 97, y1: 21, paneStart: 2, paneEnd: 98}
	if !strings.Contains(a.selection(), "REATTACHED-"+strconv.Itoa(p.cmd.Process.Pid)) {
		t.Fatal("missing shell output")
	}
	if r := c.call(tabRequest{Op: "open", W: 96, H: 10}); r.Failed || len(r.Names) != 1 {
		t.Fatal("cannot open tab")
	}
	if c.call(tabRequest{Op: "close", Index: 1}).Failed || p.exited() {
		t.Fatal("wrong shell closed")
	}
}
