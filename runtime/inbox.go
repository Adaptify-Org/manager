package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"manager/internal/driver"
	"manager/internal/inbox"
	"manager/internal/volume"
)

// InboxAddress uses the same optional project and opaque workspace as a
// task. Omitting a workspace never selects a dedicated runner.
type InboxAddress struct {
	Project     string      `json:"project,omitempty"`
	WorkspaceID workspaceID `json:"workspace_id,omitempty"`
}

func (id workspaceID) scope() string {
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// Inbox pins a trusted local application to one registered Actor and the
// exact approved profiles. No provider or tool is started here.
// Satisfies: S1.7.2.
type Inbox struct {
	host     *Host
	name     string
	revision uint64
	binding  string
	networks string
}

// OpenInbox returns nil unless both the deployment and private connection
// allow the inbox. Actor-facing MCP clients cannot select an address.
func (h *Host) OpenInbox(r *Registry, name string) *Inbox {
	access := r.AccessFor(name)
	if !slices.Contains(access.MCP["manager"], "inbox") {
		return nil
	}
	binding := driver.InboxBinding(h.home, name, r.Actors[name])
	if binding == "" {
		return nil
	}
	return &Inbox{h, name, r.Revision, binding, boardNetworks(access)}
}

var noInbox = errors.New("inbox_unavailable")

func privateFile(prefix string, parts ...string) string {
	data, _ := json.Marshal(parts)
	key := sha256.Sum256(data)
	return prefix + "-" + hex.EncodeToString(key[:]) + ".json"
}

type mailbox struct {
	file, board, actor string
}

func (b *Inbox) mailbox(project, scope string) mailbox {
	box := mailbox{actor: b.name}
	key := b.binding
	if b.networks != "" && project != "" && scope != "" {
		box.board = privateFile("board", b.networks, project, scope)
		// A changed grant or network must not inherit board messages.
		key += ":" + box.board
	}
	box.file = privateFile("inbox", key, project, scope)
	return box
}

// Update serializes short application operations with Process admission.
// The application never supplies the binding, path or Process identity.
func (b *Inbox) Update(address InboxAddress, fn func(*inbox.Queue) error) error {
	return b.locked(address, func(r *Registry, box mailbox) error {
		return b.host.updateQueue(r, box, fn)
	})
}

// Notify gives an application message first use of available space.
// Pending board changes stay behind the cursor until there is room.
func (b *Inbox) Notify(address InboxAddress, message inbox.Message) (inbox.Status, bool, error) {
	var status inbox.Status
	var duplicate bool
	err := b.locked(address, func(r *Registry, box mailbox) error {
		return b.host.withQueue(r, box, func(q *inbox.Queue) error {
			now := time.Now()
			var err error
			duplicate, err = q.Notify(message, now)
			if err == nil {
				b.host.syncBoard(r, box, q)
				status, _ = q.Inspect(now, false)
			}
			return err
		})
	})
	return status, duplicate, err
}

func (b *Inbox) locked(address InboxAddress, fn func(*Registry, mailbox) error) error {
	if address.Project != "" && !volume.ValidName(address.Project) {
		return errors.New("invalid_project")
	}
	return b.host.locked(func(r *Registry) error {
		if r.Revision != b.revision {
			return errors.New("revision_changed")
		}
		if r.Actors[b.name].RunnerInstances && address.WorkspaceID == "" {
			return errors.New("workspace_required")
		}
		current := b.host.OpenInbox(r, b.name)
		if current == nil || current.binding != b.binding || current.networks != b.networks {
			return noInbox
		}
		return fn(r, b.mailbox(address.Project, address.WorkspaceID.scope()))
	})
}

// Watch waits on the private queue and its oldest matching message. Avoid
// reading the full Process history for each idle watcher on every tick.
func (b *Inbox) Watch(ctx context.Context, address InboxAddress, watch *inbox.Watch, wait time.Duration) (inbox.Status, error) {
	until := time.Now().Add(wait)
	box := b.mailbox(address.Project, address.WorkspaceID.scope())
	path := filepath.Join(b.host.home, box.file)
	boardPath := filepath.Join(b.host.home, box.board)
	for {
		before, _ := os.Lstat(path)
		var previous os.FileInfo
		if box.board != "" {
			previous, _ = os.Lstat(boardPath)
		}
		var status inbox.Status
		var watchingBoard bool
		err := b.Update(address, func(q *inbox.Queue) error {
			watchingBoard = q.Board.Scope != "" && box.board != ""
			if watch != nil {
				if err := q.SetWatch(*watch); err != nil {
					return err
				}
				watch = nil
			}
			status, _ = q.Inspect(time.Now(), false)
			return nil
		})
		if err != nil || status.Ready > 0 || !time.Now().Before(until) {
			return status, err
		}
		// Writers replace the file atomically. Recheck even an unchanged
		// file periodically to recover crashed owners and revoked access.
		next := time.Now().Add(min(5*time.Second, time.Until(until)))
		if !status.Deadline.IsZero() && status.Deadline.Before(next) {
			next = status.Deadline
		}
		for time.Now().Before(next) {
			select {
			case <-ctx.Done():
				return inbox.Status{}, ctx.Err()
			case <-time.After(min(time.Until(next), 200*time.Millisecond)):
			}
			if replaced(path, before) || watchingBoard && replaced(boardPath, previous) {
				break
			}
		}
	}
}

func replaced(path string, before os.FileInfo) bool {
	after, _ := os.Lstat(path)
	return (before == nil) != (after == nil) || before != nil && !os.SameFile(before, after)
}

func (h *Host) updateQueue(r *Registry, box mailbox, fn func(*inbox.Queue) error) error {
	return h.withQueue(r, box, func(q *inbox.Queue) error {
		h.syncBoard(r, box, q)
		if fn == nil {
			return nil
		}
		return fn(q)
	})
}

// The queue and registry commit separately. If a Process exits between
// writes, use its committed outcome to resolve the outstanding claim.
func (h *Host) withQueue(r *Registry, box mailbox, fn func(*inbox.Queue) error) error {
	q, err := inbox.Read(filepath.Join(h.home, box.file))
	if err != nil {
		return noInbox
	}
	before, _ := json.Marshal(q)
	q.Reconcile(func(id string) string {
		for i := len(r.Processes) - 1; i >= 0; i-- {
			if r.Processes[i].ID == id {
				return r.Processes[i].Status
			}
		}
		return ""
	})
	if fn != nil {
		if err := fn(q); err != nil {
			return err
		}
	}
	after, _ := json.Marshal(q)
	if !bytes.Equal(before, after) && h.saveJSON(box.file, q) != nil {
		return noInbox
	}
	return nil
}

// Claim after admission checks. Only the direct task receives updates.
// Store the binding digest on the live Process so tool calls cannot cross
// a private profile change, even without a new registration revision.
func (h *Host) claimInbox(r *Registry, p *Process, task *driver.Task, expected *string) error {
	b := h.OpenInbox(r, p.Actor)
	if b == nil || b.binding != task.InboxBinding || expected != nil && *expected != b.binding {
		return noInbox
	}
	p.InboxBinding = b.binding
	return h.updateQueue(r, b.mailbox(p.Project, p.WorkspaceScope), func(q *inbox.Queue) error {
		if data := q.Claim(p.ID, time.Now(), false); data != "" {
			task.Inbox = "\n\n" + data
			task.Usage.InboxBytes = len(task.Inbox)
		}
		return nil
	})
}

// Inbox returns a separate MCP content block after an ordinary tool, or
// a manual check and watch controls when the Actor calls manager.inbox.
func (m messenger) Inbox(manual bool, watch *inbox.Watch) (string, error) {
	var data string
	err := m.host.locked(func(r *Registry) error {
		p := m.sender(r)
		if p == nil || p.RequestID == "" || p.InboxBinding == "" ||
			!slices.Contains(p.Access.MCP["manager"], "inbox") ||
			p.InboxBinding != driver.InboxBinding(m.host.home, m.name, p.Definition) {
			return noInbox
		}
		return m.host.updateQueue(r, p.mailbox(), func(q *inbox.Queue) error {
			if watch != nil {
				if err := q.SetWatch(*watch); err != nil {
					return err
				}
			}
			data = q.Claim(p.ID, time.Now(), manual && watch == nil)
			if manual && data == "" {
				status, _ := q.Inspect(time.Now(), false)
				encoded, _ := json.Marshal(status)
				data = string(encoded)
			}
			return nil
		})
	})
	return data, err
}
