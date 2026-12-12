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
)

// Permission records one bounded operation. The message stays on the
// waiting MCP call. Only the operator can decide a pending request.
// Satisfies: F1.16, F2.18.
type Permission struct {
	ID        string     `json:"id"`
	Process   string     `json:"process"`
	RequestID string     `json:"request_id,omitempty"`
	Actor     string     `json:"actor"`
	Target    string     `json:"target"`
	Tool      string     `json:"tool"`
	Reason    string     `json:"reason"`
	State     string     `json:"state"`
	Scope     string     `json:"scope,omitempty"`
	Created   time.Time  `json:"created"`
	Deadline  time.Time  `json:"deadline"`
	Decided   *time.Time `json:"decided,omitempty"`
	Closed    *time.Time `json:"closed,omitempty"`
	Binding   string     `json:"binding"`
}

func (q *Permission) close(state string, now time.Time) {
	q.State, q.Closed = state, &now
}

func (p *Process) expirePermissions(now time.Time) {
	for i := range p.Permissions {
		q := &p.Permissions[i]
		if q.State == "pending" && !now.Before(q.Deadline) {
			q.close("expired", q.Deadline)
		} else if !p.active() && (q.State == "pending" || q.State == "approved" && q.Scope != "always") {
			q.close("expired", now)
		}
	}
}

// Bind both ends to their actual definitions and effective networks.
// Reusing a name for a different Identity or Role cannot inherit approval.
func (r *Registry) binding(actor, target string) string {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, name := range []string{actor, target} {
		a := r.Actors[name]
		_ = enc.Encode(name)
		_ = enc.Encode(a)
		_ = enc.Encode(r.Roles[a.Role])
		_ = enc.Encode(r.AccessFor(name))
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
	if p == nil || !slices.Contains(p.Access.MCP["manager"], "request") {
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
		q.Binding != r.binding(m.name, target) {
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

func (m messenger) beginRequest(target, reason string) (Permission, error) {
	var request Permission
	err := m.host.locked(func(r *Registry) error {
		p := m.mayRequest(r, target)
		if p == nil {
			return unavailable
		}
		for _, q := range r.Permissions(false) {
			if q.Process == p.ID && q.State == "pending" {
				return errors.New("another permission is pending")
			}
			if q.Actor == m.name && q.Target == target && q.State == "approved" && q.Scope != "once" {
				m.permission = q.ID
				if m.canSend(r, p, target) {
					request = q
					return nil
				}
			}
		}
		now := time.Now().UTC()
		request = Permission{ID: rand.Text(), Actor: p.Actor, Process: p.ID, RequestID: p.RequestID,
			Tool: "manager.send", Target: target, Reason: reason, State: "pending", Created: now,
			Deadline: now.Add(90 * time.Second), Binding: r.binding(p.Actor, target)}
		p.Permissions = append(p.Permissions, request)
		return m.host.save(r)
	})
	return request, err
}

// Request is the only agent-facing escalation operation. A denial is an
// ordinary tool result so the agent can continue without calling its peer.
func (m messenger) Request(ctx context.Context, actor, reason, message string) (string, error) {
	if !slices.Contains([]string{"review", "clarification", "assistance"}, reason) ||
		len(message) > 65536 || strings.TrimSpace(message) == "" || ctx.Err() != nil {
		return "", errors.New("expected a teammate, review, clarification or assistance, and a message up to 64 KiB")
	}
	q, err := m.beginRequest(actor, reason)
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
	if q.State != "approved" {
		return "Permission " + q.State + ". The message was not sent.", nil
	}
	return m.Send(ctx, actor, message)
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
