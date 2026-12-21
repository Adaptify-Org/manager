package direct

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"manager/internal/harness"
)

// BoundTask is the one-way transition from an idle folder chat. Prepare it
// before leaving that UI, so a failed save or busy root leaves the old chat
// usable. Keep both new locks through startup; never reopen by latest.
type BoundTask struct {
	lease *TaskLease
	next  *conversation
}

// CanBindTask is for the local UI, between turns. No implicit upgrade from
// chat-only, Actor, private copy, ephemeral, Classic or another task.
func (chat *Chat) CanBindTask() bool {
	c := chat.c
	return c != nil && c.session != nil && c.live && c.engine != nil && c.engine.state != nil && c.launch.task == nil && c.launch.owner == "" && c.launch.repo == "" && c.launch.shell && chat.ID == c.session.id
}

func (chat *Chat) BindTask(s *TreeStore, id, stamp string) (*BoundTask, error) {
	if s == nil || !chat.CanBindTask() || chat.Pending() != 0 {
		return nil, errors.New("bind an idle personal Live Bash chat")
	}
	c := chat.c
	dir, err := filepath.EvalSymlinks(c.cwd)
	if err != nil || dir != s.source || c.session.saved.Binding != c.session.binding(c.bindingBase, c.engine.key, c.modelID) {
		return nil, errors.New("chat source changed")
	}
	lease, err := s.Work(id, stamp)
	if err != nil {
		return nil, err
	}
	bound := &BoundTask{lease: lease}
	ok := false
	defer func() {
		if !ok {
			bound.Close()
		}
	}()
	// The source is a recovery point, never a reference that can redirect a
	// task. Allocate a separate history even when the task has earlier work.
	if err = c.session.save(c.Harness); err != nil {
		return nil, err
	}
	o := c.launch
	o.task, o.freshTask, o.latest, o.fork, o.setup = lease, false, false, false, false
	o.saveRunner, o.terminal = nil, nil
	root, err := harnessDir(fingerprint(lease.dir, o.scope(), ""))
	if err != nil {
		return nil, err
	}
	dst, err := openSessionIn(root, "", false)
	if err != nil {
		return nil, err
	}
	o.resume = dst.id
	next := &conversation{session: dst, Harness: &harness.Harness{Boundaries: harness.Boundaries{AllowCompact: c.Boundaries.AllowCompact}}, interactive: true, streaming: c.streaming, verbose: c.verbose, modelID: c.modelID}
	bound.next = next
	engine := *c.engine
	if err = dst.bind(next.Harness, c.bindingBase, engine.key, c.modelID); err != nil {
		return nil, err
	}
	if err = next.Resume(c.Transcript()); err != nil {
		return nil, err
	}
	// Preserve edits, original exchanges and the private Desk, not grants,
	// undo state, tools, credentials on disk, or the old workspace's guidance.
	state := *engine.state
	if err = state.ResetRoutingID(); err != nil {
		return nil, err
	}
	state.TaskShown, state.DeskShown, state.Instructions, state.Imported = "", "", "", true
	engine.state, dst.saved.Engine = &state, &state
	next.engine = &engine
	next.configureSwitch(o, c.bindingBase, engine.key)
	tree, err := lease.current()
	if err != nil || tree.Stamp(id) != stamp {
		return nil, errTreeChanged
	}
	if err = dst.save(next.Harness); err != nil {
		return nil, err
	}
	ok = true
	return bound, nil
}

func (b *BoundTask) Close() {
	if b.next != nil {
		b.next.session.close()
		b.next = nil
	}
	if b.lease != nil {
		b.lease.Close()
		b.lease = nil
	}
}

// Run only after the previous UI, its Bash executor and session are closed.
// A new local executor rebuilds project instructions, tools and undo scope.
func (b *BoundTask) Run(terminal Terminal, window string) (err error) {
	defer b.Close()
	l, c := b.lease, b.next
	if terminal == nil || l == nil || c == nil {
		return errors.New("missing task session")
	}
	if _, err = l.current(); err != nil {
		return err
	}
	here, err := os.Open(".")
	if err != nil {
		return err
	}
	defer here.Close()
	if err = os.Chdir(l.dir); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, here.Chdir()) }()
	l.ShowWorker(c.modelID, window)
	c.terminal = terminal
	err = c.local(context.Background(), l.dir, os.Stdin, os.Stdout)
	return errors.Join(err, l.finishWork(c.undo))
}
