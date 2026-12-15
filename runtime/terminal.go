package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"manager/internal/driver"
	"manager/internal/shell"
	"manager/internal/volume"
)

// TerminalVolumes advertises only the private aliases of this live instance.
// Satisfies: S1.19.3.
func (m messenger) TerminalVolumes() string {
	if m.binding.Terminal.Root == "" {
		return ""
	}
	r, err := m.host.Snapshot()
	if err != nil {
		return ""
	}
	p := m.sender(&r)
	if p == nil || p.InstanceID == "" || p.Handoff != nil || p.TerminalBinding != m.binding.TerminalKey {
		return ""
	}
	return driver.VolumeChoices(driver.TerminalVolumes(m.host.home, m.name, p.Project, p.TerminalBinding, p.Definition))
}

func (m messenger) attachment(p *Process, q *Permission) (shell.Attachment, bool) {
	volumes := driver.TerminalVolumes(m.host.home, m.name, p.Project, p.TerminalBinding, p.Definition)
	entry, ok := volumes[q.Volume]
	if !ok || q.Mode != "ro" && (q.Mode != "rw" || entry.Mode != "rw") {
		return shell.Attachment{}, false
	}
	entry.Mode = q.Mode
	return entry, true
}

// Derive the target, project, operation and binding on the host. A read
// grant cannot authorize a write, even on the same instance and checkout.
func (m messenger) resolveTerminal(r *Registry, q *Permission) (*Process, string) {
	p := m.sender(r)
	if p == nil || p.InstanceID == "" || p.RequestID == "" || p.Project == "" || p.Handoff != nil ||
		!slices.Contains(p.Access.MCP["manager"], "shell") || !volume.ValidName(q.Volume) {
		return nil, ""
	}
	config, ok := p.shellBinding(m.host.home)
	if !ok || config.Terminal.Root == "" {
		return nil, ""
	}
	if _, ok := m.attachment(p, q); !ok {
		return nil, ""
	}
	target, reason := "/mnt/"+q.Volume, "inspect"
	if q.Mode == "rw" {
		reason = "edit"
	}
	if q.ID != "" && (q.Project != p.Project || q.Target != target || q.Reason != reason) {
		return nil, ""
	}
	q.Target, q.Project, q.Reason = target, p.Project, reason
	data, _ := json.Marshal([]any{"terminal-v1", p.Actor, p.Definition.Bound(), p.Access, p.Brief, p.Project,
		p.TerminalBinding, p.WorkspaceScope, q.Volume, q.Mode})
	return p, p.bindInstance(fmt.Sprintf("%x", sha256.Sum256(data)))
}

// MountedShell holds the original MCP call while waiting. The command
// stays out of the registry. Consume single-use grants under the lock.
func (m messenger) MountedShell(ctx context.Context, spec, command string, wait time.Duration) (string, error) {
	name, mode, set := strings.Cut(spec, ":")
	if !set {
		mode = "ro"
	}
	if ctx.Err() != nil || m.scratch == nil || !volume.ValidName(name) || mode != "ro" && mode != "rw" {
		return "", unavailable
	}
	want := Permission{Tool: "manager.shell", Volume: name, Mode: mode}
	return m.authorize(ctx, want, func(m messenger) (string, error) {
		// Wait for the turn only after the operator's decision, so a pending
		// request holds up no other command, and check the grant once it comes.
		release, err := m.scratch.Turn(ctx)
		if err != nil {
			return "", stalePermission
		}
		defer release()
		var extra shell.Attachment
		err = m.host.locked(func(r *Registry) error {
			p, binding := m.resolveTerminal(r, &want)
			q := r.permission(m.permission)
			if p == nil || q == nil || q.State != "approved" || q.Tool != want.Tool || q.Actor != p.Actor ||
				q.Binding != binding || q.Mode != mode || q.Volume != name || !m.inScope(q, p) ||
				p.TerminalBinding != m.binding.TerminalKey || m.unlimited != (r.Timeout(m.name) == 0) || ctx.Err() != nil {
				return stalePermission
			}
			var ok bool
			extra, ok = m.attachment(p, q)
			if !ok {
				return stalePermission
			}
			if q.Scope == "once" {
				m.recordSend(r)
				return m.host.save(r)
			}
			return nil
		})
		if err != nil || ctx.Err() != nil {
			return "", stalePermission
		}
		return m.scratch.RunMounted(ctx, m.binding, name, extra, command, shell.Call{Wait: wait, Shown: m.output})
	})
}
