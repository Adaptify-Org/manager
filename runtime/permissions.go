package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"manager/internal/services"
)

// Permission records one bounded operation. The message stays on the
// waiting MCP call. Only the operator can decide a pending request.
// Satisfies: F1.16, F2.18.
type Permission struct {
	Project    string    `json:"source_project,omitempty"`
	Mode       string    `json:"mode,omitempty"`
	Account    string    `json:"account,omitempty"`
	Model      string    `json:"model,omitempty"`
	InstanceID string    `json:"instance_id,omitempty"`
	Mount      string    `json:"mount,omitempty"`
	Saved      []string  `json:"saved_volumes,omitempty"`
	Volume     string    `json:"volume,omitempty"`
	ID         string    `json:"id"`
	Process    string    `json:"process"`
	RequestID  string    `json:"request_id,omitempty"`
	Actor      string    `json:"actor"`
	Target     string    `json:"target"`
	Tool       string    `json:"tool"`
	Reason     string    `json:"reason"`
	State      string    `json:"state"`
	Scope      string    `json:"scope,omitempty"`
	Created    time.Time `json:"created"`
	// Deadline is the task's own deadline: a request waits as long as its
	// task may run. A task without one leaves it zero, and the request
	// waits until the task ends.
	Deadline time.Time  `json:"deadline,omitzero"`
	Decided  *time.Time `json:"decided,omitempty"`
	Closed   *time.Time `json:"closed,omitempty"`
	Binding  string     `json:"binding"`

	// Parent and Thread name, for a reply to a message, the Process that
	// sent it and the thread it named, so the sender's session shows the
	// request and which teammate asks.
	Parent string `json:"parent,omitempty"`
	Thread string `json:"thread,omitempty"`
}

func (q *Permission) close(state string, now time.Time) {
	q.State, q.Closed = state, &now
}

func (p *Process) expirePermissions(now time.Time) {
	for i := range p.Permissions {
		q := &p.Permissions[i]
		if q.State == "pending" && !q.Deadline.IsZero() && !now.Before(q.Deadline) {
			q.close("expired", q.Deadline)
		} else if !p.active() && (q.State == "pending" || q.State == "approved" && q.Scope != "always") {
			q.close("expired", now)
		}
	}
}

// Scope remembered approvals to the account, the model and that account's
// binding, and even when two instances use the same policy. Unscoped requests
// retain their original binding.
func (p *Process) bindInstance(binding string) string {
	if p != nil && p.AccountBinding != "" {
		binding = fmt.Sprintf("%x", sha256.Sum256([]byte(binding+":"+p.AccountBinding)))
	}
	if p == nil || p.InstanceID == "" {
		return binding
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(binding+":"+p.InstanceID)))
}

// Bind both ends to their actual definitions and effective networks.
// Reusing a name for a different Identity or Role cannot inherit approval.
// Each Actor hashes in its bound form, so a renamed field keeps the key.
func (r *Registry) binding(actor, target string) string {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, name := range []string{actor, target} {
		a := r.Actors[name]
		_ = enc.Encode(name)
		_ = enc.Encode(a.Bound())
		_ = enc.Encode(r.Roles[a.Role])
		_ = enc.Encode(r.AccessFor(name))
		// Terminal sessions supply their own connection. No later attachment
		// (even to the same Actor) can inherit a messaging approval.
		if p := r.Live(name); p != nil && p.Partner {
			_ = enc.Encode(p.ID)
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func (r *Registry) permission(id string) *Permission {
	for i := range r.Processes {
		for j := range r.Processes[i].Permissions {
			q := &r.Processes[i].Permissions[j]
			if q.ID == id {
				return q
			}
		}
	}
	return nil
}

// Permissions lists current decisions or the full audit history.
func (r Registry) Permissions(all bool) []Permission {
	var out []Permission
	for _, p := range r.Processes {
		for _, q := range p.Permissions {
			if all || q.State == "pending" || q.State == "approved" {
				out = append(out, q)
			}
		}
	}
	return out
}

var stalePermission = errors.New("permission unavailable, expired or changed")

func (m messenger) mayRequest(r *Registry, target string) *Process {
	p := m.sender(r)
	if p == nil || p.From != "" || !slices.Contains(p.Access.MCP["manager"], "request") {
		return nil
	}
	if _, ok := m.peer(r, p, target); !ok {
		return nil
	}
	return p
}

func (m messenger) canSend(r *Registry, p *Process, target string) bool {
	if m.permission == "" {
		return slices.Contains(p.Access.MCP["manager"], "send")
	}
	q := r.permission(m.permission)
	if q == nil || q.State != "approved" || q.Actor != m.name || q.Tool != "manager.send" ||
		q.Target != target || !slices.Contains(p.Access.MCP["manager"], "request") ||
		q.Binding != p.bindInstance(r.binding(m.name, target)) {
		return false
	}
	return m.inScope(q, p)
}

func (m messenger) inScope(q *Permission, p *Process) bool {
	if q.InstanceID != p.InstanceID {
		return false
	}
	switch q.Scope {
	case "once", "run":
		return q.Process == p.ID
	case "always":
		return m.host.hasOverride(*q)
	}
	return false
}

// Called under the reservation lock after rechecking the recipient and
// before delivery. Concurrent requests cannot spend the same single use.
func (m messenger) recordSend(r *Registry) {
	if q := r.permission(m.permission); q.Scope == "once" {
		q.close("used", time.Now().UTC())
	}
}

func (m messenger) beginRequest(want Permission) (Permission, error) {
	var request Permission
	err := m.host.locked(func(r *Registry) error {
		p := m.resolve(r, &want)
		if p == nil {
			return unavailable
		}
		for _, q := range r.Permissions(false) {
			if q.Process == p.ID && q.State == "pending" {
				return errors.New("another permission is pending")
			}
			if q.Actor == m.name && q.Target == want.Target && q.Tool == want.Tool && q.Volume == want.Volume &&
				q.Binding == want.Binding && q.State == "approved" && q.Scope != "once" {
				if m.inScope(&q, p) {
					request = q
					return nil
				}
			}
		}
		now := time.Now().UTC()
		request = want
		request.Account, request.Model = p.Account, p.Model
		request.ID, request.Actor, request.Process, request.RequestID = rand.Text(), p.Actor, p.ID, p.RequestID
		if p.From != "" {
			request.Parent, request.Thread = p.ParentID, p.Thread
		}
		request.State, request.Created = "pending", now
		if p.Deadline != nil {
			request.Deadline = p.Deadline.UTC()
		}
		p.Permissions = append(p.Permissions, request)
		return m.host.save(r)
	})
	return request, err
}

// Request asks to message a teammate. A denial is an
// ordinary tool result so the agent can continue without calling its peer.
func (m messenger) Request(ctx context.Context, actor, reason, message string) (services.Reply, error) {
	if !slices.Contains([]string{"review", "clarification", "assistance"}, reason) ||
		len(message) > services.RequestLimit || strings.TrimSpace(message) == "" || ctx.Err() != nil {
		return services.Reply{}, fmt.Errorf("expected a teammate, review, clarification or assistance, and a message up to %d bytes", services.RequestLimit)
	}
	// An approved message is sent as send sends it, Manager's line and all.
	var head string
	answer, err := m.authorize(ctx, Permission{Tool: "manager.send", Target: actor, Reason: reason}, func(m messenger) (string, error) {
		reply, err := m.Send(ctx, services.Message{Actor: actor, Message: message})
		head = reply.Head
		return reply.Answer, err
	})
	return services.Reply{Head: head, Answer: answer}, err
}

func (m messenger) authorize(ctx context.Context, want Permission, perform func(messenger) (string, error)) (string, error) {
	q, err := m.beginRequest(want)
	if err != nil {
		return "", err
	}
	m.permission = q.ID
	if q.State == "pending" {
		defer m.cancelRequest()
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for q.State == "pending" {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-ticker.C:
			}
			r, err := Read(m.host.home)
			if err != nil || r.permission(q.ID) == nil {
				return "", stalePermission
			}
			q = *r.permission(q.ID)
		}
	}
	if q.Tool == "manager.mount" {
		if q.State == "used" {
			return m.authorize(ctx, want, perform)
		}
		return "Permission " + q.State + ". The volume was not attached.", nil
	}
	if q.State != "approved" {
		if want.Tool == "manager.shell" {
			return "Permission " + q.State + ". The command did not run.", nil
		}
		if want.Tool == "manager.workspace" {
			return "Permission " + q.State + ". The workspace was not inspected.", nil
		}
		if want.Tool == "manager.read" {
			return "Permission " + q.State + ". The file was not read.", nil
		}
		return "Permission " + q.State + ". The message was not sent.", nil
	}
	return perform(m)
}

func (m messenger) cancelRequest() {
	_ = m.host.locked(func(r *Registry) error {
		q := r.permission(m.permission)
		if q != nil && q.Process == m.id && (q.State == "pending" || q.Scope == "once" && q.State == "approved") {
			q.close("expired", time.Now().UTC())
			return m.host.save(r)
		}
		return nil
	})
}
