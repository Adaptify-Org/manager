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
}

// OpenInbox returns nil unless both the deployment and private connection
// allow the inbox. Actor-facing MCP clients cannot select an address.
func (h *Host) OpenInbox(r *Registry, name string) *Inbox {
	if !slices.Contains(r.AccessFor(name).MCP["manager"], "inbox") {
		return nil
	}
	binding := driver.InboxBinding(h.home, name, r.Actors[name])
	if binding == "" {
		return nil
	}
	return &Inbox{h, name, r.Revision, binding}
}

var noInbox = errors.New("inbox_unavailable")

func inboxFile(binding, project, scope string) string {
	data, _ := json.Marshal([]string{binding, project, scope})
	key := sha256.Sum256(data)
	return "inbox-" + hex.EncodeToString(key[:]) + ".json"
}

// Update serializes short application operations with Process admission.
// The application never supplies the binding, path or Process identity.
func (b *Inbox) Update(address InboxAddress, fn func(*inbox.Queue) error) error {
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
		if current == nil || current.binding != b.binding {
			return noInbox
		}
		file := inboxFile(b.binding, address.Project, address.WorkspaceID.scope())
		return b.host.updateQueue(r, file, fn)
	})
}

// Watch waits on the private queue and its oldest matching message. Avoid
// reading the full Process history for each idle watcher on every tick.
func (b *Inbox) Watch(ctx context.Context, address InboxAddress, watch *inbox.Watch, wait time.Duration) (inbox.Status, error) {
	until := time.Now().Add(wait)
	path := filepath.Join(b.host.home, inboxFile(b.binding, address.Project, address.WorkspaceID.scope()))
	for {
		before, _ := os.Lstat(path)
		var status inbox.Status
		err := b.Update(address, func(q *inbox.Queue) error {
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
			after, _ := os.Lstat(path)
			if (before == nil) != (after == nil) || before != nil && !os.SameFile(before, after) {
				break
			}
		}
	}
}

// The queue and registry commit separately. If a Process exits between
// writes, use its committed outcome to resolve the outstanding claim.
func (h *Host) updateQueue(r *Registry, file string, fn func(*inbox.Queue) error) error {
	q, err := inbox.Read(filepath.Join(h.home, file))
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
	if !bytes.Equal(before, after) && h.saveJSON(file, q) != nil {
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
	file := inboxFile(b.binding, p.Project, p.WorkspaceScope)
	return h.updateQueue(r, file, func(q *inbox.Queue) error {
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
		file := inboxFile(p.InboxBinding, p.Project, p.WorkspaceScope)
		return m.host.updateQueue(r, file, func(q *inbox.Queue) error {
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
