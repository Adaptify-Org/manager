package cli

import (
	"context"
	"time"

	"manager/internal/direct"
)

// Like an update, leave the original terminal before starting the new one.
// This transition is local; it is not a request from a model or a task file.
type taskBinding struct {
	session *direct.BoundTask
	outline *workOutline
}

func (*taskBinding) Error() string { return "continue in task workspace" }

func (b *taskBinding) run() error {
	o := b.outline
	var dock terminalDock
	defer dock.stop()
	err := b.session.Run(func(ctx context.Context, session *direct.Chat) error {
		return harnessScreen(ctx, session, &dock, func(d *harnessView) error {
			d.outline = o
			o.workers = o.store.Workers(o.tree)
			d.releaseNotice = "Bound to task · original chat saved · Live Bash in task workspace"
			d.noticeUntil = time.Now().Add(20 * time.Second)
			return nil
		})
	}, o.window.address())
	if err != nil {
		return err
	}
	return browseTasksAt(o.store, o.target, o.fresh, "", o.active)
}

func (a *terminalApp) bindTask(confirm bool) bool {
	ch := a.partner.chat
	d := ch.direct
	o := d.outline
	id := o.selected()
	if !o.canBind || o.active != "" || o.review == "" || o.stale || id == "" || o.review != o.tree.Stamp(id) || o.tree.Node(id).Closed {
		o.cancelReview()
		o.notice = "Task changed · select again"
		return false
	}
	if !ch.canLeaveTask() || len(a.dock.tabs) > 0 || a.dock.remote != nil || d.link != nil || d.team != nil || d.board != nil && (len(d.board.chats) != 0 || d.board.chat != nil) {
		o.cancelReview()
		o.notice = "Finish work, drafts, tabs and team chats first"
		return false
	}
	if !confirm {
		o.binding = true
		o.scroll = 0
		o.notice = ""
		return false
	}
	if !o.binding {
		return false
	}
	bound, err := d.session.BindTask(o.store, id, o.review)
	o.cancelReview()
	if err != nil {
		o.notice = "Cannot bind · " + err.Error()
		o.scan()
		return false
	}
	next := newWorkOutline(o.store, o.tree, id)
	next.window = o.window
	o.bound = &taskBinding{bound, next}
	return true
}
