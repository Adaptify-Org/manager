package runtime

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Override is a project-private Compose fragment for exactly one Actor and
// one recipient. Shared definitions and login files are never rewritten.
// Satisfies: F2.18.
type Override struct {
	File    string `json:"file"`
	Content string `json:"content"`
	Confirm string `json:"confirm"`
}

// Preview describes the exact new file. Approval also needs a live request
// under the original policy. Possessing the preview alone grants no access.
func (q Permission) Preview() Override {
	file := "permission-" + q.ID + ".compose.yaml"
	grant := q.Tool + ":" + q.Target
	if q.Tool == "manager.shell" {
		grant = q.Tool + ":" + q.Project + ":" + q.Volume + ":" + q.Target + ":" + q.Mode
	}
	if q.Tool == "manager.read" || q.Tool == "manager.workspace" {
		grant = q.Tool + ":" + q.Volume + ":" + q.Target
	}
	content := fmt.Sprintf("version: 1\nactors:\n  %q:\n    permissions: [%q]\n", q.Actor, grant)
	if q.Tool == "manager.mount" {
		file = "mount-" + q.Actor + ".compose.yaml"
		data, _ := mountConfig(q.Actor, q.Saved)
		content = string(data)
	}
	sum := sha256.Sum256([]byte(file + "\n" + q.Binding + "\n" + content))
	return Override{file, content, fmt.Sprintf("%x", sum)}
}

func (h *Host) hasOverride(q Permission) bool {
	v := q.Preview()
	if !idPattern.MatchString(q.ID) {
		return false
	}
	f, err := os.OpenFile(filepath.Join(h.home, v.File), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(v.Content)+1)))
	return err == nil && bytes.Equal(data, []byte(v.Content))
}

// Create exclusively. A file without an approved registry entry is inert.
func (h *Host) createOverride(q Permission, confirm string) error {
	v := q.Preview()
	if !idPattern.MatchString(q.ID) || confirm != v.Confirm {
		return errors.New("review the permanent permission preview before confirming")
	}
	f, err := os.OpenFile(filepath.Join(h.home, v.File), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString(v.Content); err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Decide accepts only an operator command, never an MCP method. A caller
// supplying a request ID pins a decision to its own application turn.
func (h *Host) Decide(id, request, decision, confirm string) (Permission, error) {
	var result Permission
	err := h.locked(func(r *Registry) error {
		q := r.permission(id)
		if q == nil || request != "" && q.RequestID != request {
			return stalePermission
		}
		now := time.Now().UTC()
		if decision == "revoke" {
			if q.State != "approved" {
				return stalePermission
			}
			q.close("revoked", now)
		} else {
			if q.State != "pending" || !q.Deadline.IsZero() && !now.Before(q.Deadline) {
				return stalePermission
			}
			if decision == "deny" {
				q.close("denied", now)
			} else {
				m := messenger{host: h, name: q.Actor, id: q.Process}
				if m.resolve(r, q) == nil {
					return stalePermission
				}
				if q.Tool == "manager.mount" {
					if err := m.approveMount(r, q, decision, confirm); err != nil {
						return err
					}
				} else {
					switch decision {
					case "once", "run":
					case "always":
						if err := h.createOverride(*q, confirm); err != nil {
							return err
						}
					default:
						return errors.New("unknown permission decision")
					}
					q.State, q.Scope = "approved", decision
				}
			}
			q.Decided = &now
		}
		result = *q
		return h.save(r)
	})
	return result, err
}
