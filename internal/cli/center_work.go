// Work chat uses a stable board but separate runner copies per actor. No
// source path or shell command comes from the operator's chat messages.
// Satisfies: S2.7.4.
package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"manager/internal/project"
)

func (c *center) workBoard(team project.Project, actor, name string) error {
	id := fmt.Sprintf("%x", sha256.Sum256([]byte("manager-center-v1:"+team.ID+":"+name)))
	next := &center{integrated: c.integrated, options: c.options, chats: c.chats}
	if err := next.connect(team, actor, name, id); err != nil {
		return err
	}
	next.work = true
	next.refresh()
	if next.problem != "" {
		return fmt.Errorf("%s", next.problem)
	}
	next.openChat()
	if next.chat == nil {
		return fmt.Errorf("work chat unavailable: %s", next.notice)
	}
	*c = *next
	return nil
}

// Keep the bytes out of process history. Export rechecks the grants and
// compares a fresh capture rather than saving a changed or revoked diff.
type workDiff struct {
	patch         []byte
	lines         []string
	width, scroll int
	status        string
	saved         string
	cancel        context.CancelFunc
	done          chan diffResult
}
type diffResult struct {
	patch []byte
	err   error
}

func (c *center) diffResult() <-chan diffResult {
	if c.chat == nil || c.chat.diff == nil {
		return nil
	}
	return c.chat.diff.done
}
func (ch *centerChat) loadDiff() {
	if ch.diff == nil {
		ch.diff = &workDiff{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	session := ch.session
	done := make(chan diffResult, 1)
	ch.diff.done, ch.diff.cancel, ch.diff.status = done, cancel, "Checking private copy…"
	go func() { p, err := session.WorkPatch(ctx); done <- diffResult{p, err} }()
}
func (ch *centerChat) finishDiff(res diffResult) {
	d := ch.diff
	d.cancel()
	d.done = nil
	if res.err != nil {
		d.status = res.err.Error()
		d.patch, d.lines, d.width = nil, nil, 0
		return
	}
	if len(d.patch) == 0 {
		d.patch, d.width = res.patch, 0
		d.status = "No changes"
		if len(d.patch) > 0 {
			d.status = "Private diff · not applied"
		}
		return
	}
	if !bytes.Equal(d.patch, res.patch) {
		d.status = "Copy changed · reopen diff"
		d.patch, d.lines, d.width = nil, nil, 0
		return
	}
	f, err := os.CreateTemp(ch.team.Dir, "review-*.patch")
	if err == nil {
		_, err = f.Write(d.patch)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(f.Name())
		} else {
			d.saved = f.Name()
			d.status = "Saved · not applied"
			d.width = 0
			return
		}
	}
	d.status = "Could not save patch"
}
func (ch *centerChat) diffKey(key string) {
	d := ch.diff
	if d.done != nil {
		if key == "x" {
			d.cancel()
		}
		return
	}
	switch key {
	case "h", "Esc", "q":
		ch.diff = nil
	case "p":
		if len(d.patch) > 0 && d.saved == "" {
			ch.loadDiff()
		}
	}
}
func (c *center) drawDiff(put func(int, tcell.Style, string), accent, warning tcell.Style, width, h int) {
	d := c.chat.diff
	put(1, accent, d.status)
	hint := "h back"
	if d.done != nil {
		hint = "x cancel"
	} else if len(d.patch) > 0 && d.saved == "" {
		hint = "j/k scroll   p save patch   h back"
	}
	if d.width != width {
		d.lines = wrapCenter(strings.ReplaceAll(string(d.patch), "\t", "  "), width)
		if d.saved != "" {
			d.lines = append(wrapCenter(filepath.Clean(d.saved)+"\n", width), d.lines...)
			d.scroll = 0
		}
		d.width = width
	}
	c.pageSize = h - 6
	d.scroll = min(d.scroll, max(0, len(d.lines)-c.pageSize))
	for i, l := range d.lines[d.scroll:min(len(d.lines), d.scroll+c.pageSize)] {
		style := tcell.StyleDefault
		if strings.HasPrefix(l, "+") {
			style = accent
		} else if strings.HasPrefix(l, "-") {
			style = warning
		}
		put(3+i, style, l)
	}
	put(h-2, accent, hint)
}

const workGuide = " You are in a persistent private Git copy, not the host checkout. Use manager.shell as needed to check the tree and Edda evidence under knowledge/. Investigating does not imply editing. Implement and verify agreed changes there. Report evidence and any blockers. Never claim the host has changed."

// Start a session without spending a turn or changing the work tree.
func (ch *centerChat) beginWork(id string) error {
	s, peer, err := ch.link.WorkSession(ch.key.address, id)
	if err != nil {
		return err
	}
	ch.session, ch.peer, ch.sessionID = s, peer, id
	return nil
}
