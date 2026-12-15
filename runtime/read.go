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
	"manager/internal/volume"
)

type fileAccess struct {
	process                           *Process
	storage                           volume.Storage
	source, target, relative, binding string
	mounts                            Mounts
	attached                          bool
}

// file resolves a listed file or inspection scope. A missing mount can only be proposed
// for a trusted application project. The tool has no source or host argument.
// Satisfies: F1.17, F1.18.
func (m messenger) file(r *Registry, path string, inspect bool) *fileAccess {
	p := m.sender(r)
	if p == nil || p.RequestID == "" || !p.Definition.Agent.ModelTask() || !volume.ValidPath(path) || !slices.Contains(p.Access.MCP["manager"], "read") {
		return nil
	}
	if inspect && !slices.Contains(p.Access.MCP["manager"], "workspace") {
		return nil
	}
	mounts, err := m.host.mounts(m.name, p.Definition, p)
	active := mounts.forProject(p.Project)
	if err != nil || p.Definition.ValidateVolumes(active) != nil {
		return nil
	}
	for _, target := range p.Definition.Agent.Volumes {
		relative, ok := strings.CutPrefix(path, target+"/")
		if !ok && !(inspect && path == target) {
			continue
		}
		if path == target {
			relative = ""
		}
		source, attached := p.Project, false
		for _, spec := range active {
			alias, dest, _ := volume.Parse(spec)
			if dest == target {
				source, attached = alias, true
				break
			}
		}
		if source == "" || p.Project != "" && source != p.Project {
			return nil
		}
		v, ok := driver.Storage(m.host.home, m.name, p.Definition, source)
		if !ok || v.Project != "" && v.Project != p.Project {
			return nil
		}
		if inspect && !v.Covers(relative) || !inspect && !v.Allows(relative) {
			return nil
		}
		data, _ := json.Marshal([]any{m.name, p.Definition.Bound(), p.Access, p.Brief, p.Project, source, target, v})
		return &fileAccess{p, v.Storage, source, target, relative, p.bindInstance(fmt.Sprintf("%x", sha256.Sum256(data))), mounts, attached}
	}
	return nil
}

// resolve derives a binding on first request and checks it on approval.
// File and message permissions are disjoint, including their saved grants.
func (m messenger) resolve(r *Registry, q *Permission) *Process {
	var p *Process
	var binding string
	switch q.Tool {
	case "manager.shell":
		p, binding = m.resolveTerminal(r, q)
	case "manager.send":
		p = m.mayRequest(r, q.Target)
		binding = p.bindInstance(r.binding(m.name, q.Target))
	case "manager.read", "manager.workspace", "manager.mount":
		inspect := q.Tool == "manager.workspace" || q.Tool == "manager.mount" && q.Reason == "inspect"
		file := m.file(r, q.Target, inspect)
		if file == nil {
			return nil
		}
		p, binding = file.process, file.binding
		if q.ID != "" && (q.Volume != file.source || (q.Tool != "manager.mount") != file.attached) {
			return nil
		}
		q.Volume = file.source
		if !file.attached {
			spec := file.source + ":" + file.target + ":ro"
			after := append(slices.Clone(file.mounts.Saved), spec)
			if q.ID != "" && (q.Mount != file.target || !slices.Equal(q.Saved, after)) {
				return nil
			}
			q.Tool, q.Reason, q.Mount, q.Saved = "manager.mount", "mount", file.target, after
			if inspect {
				q.Reason = "inspect"
			}
		}
	default:
		return nil
	}
	if p == nil || q.ID != "" && (q.Actor != m.name || q.Binding != binding || q.InstanceID != p.InstanceID) {
		return nil
	}
	q.Binding = binding
	q.InstanceID = p.InstanceID
	return p
}

// A mount decision cannot consume or create a file grant. The caller waits
// on a second decision unless that exact file already has a valid grant.
func (m messenger) approveMount(r *Registry, q *Permission, decision, confirm string) error {
	f := m.file(r, q.Target, q.Reason == "inspect")
	if f == nil || f.attached || f.binding != q.Binding {
		return stalePermission
	}
	spec := q.Volume + ":" + q.Mount + ":ro"
	switch decision {
	case "once", "run":
		f.process.Volumes = append(f.process.Volumes, spec)
		q.Scope = "run"
	case "always":
		if q.Preview().Confirm != confirm || !slices.Equal(q.Saved, append(f.mounts.Saved, spec)) {
			return stalePermission
		}
		f.mounts.Saved = q.Saved
		if err := f.mounts.save(q.Actor); err != nil {
			return err
		}
		q.Scope = "always"
	default:
		return stalePermission
	}
	q.close("used", time.Now().UTC())
	return nil
}

// Read waits for a decision, then rechecks the exact attachment under the
// registry lock. Only a successful reservation can open the approved file.
// Satisfies: F1.17.
func (m messenger) Read(ctx context.Context, path string, offset int64) (string, error) {
	if ctx.Err() != nil || !volume.ValidPath(path) || offset < 0 {
		return "", unavailable
	}
	return m.useVolume(ctx, Permission{Tool: "manager.read", Target: path, Reason: "read"}, func(file *fileAccess) (string, error) {
		return file.storage.Read(file.relative, offset, m.output)
	})
}

// Workspace asks for bounded inspection of a virtual scope. Search terms
// stay on the MCP call. No inspection grant can be used to call Read.
// Satisfies: F1.18.
func (m messenger) Workspace(ctx context.Context, query volume.Query) (string, error) {
	if ctx.Err() != nil || !query.Valid() {
		return "", unavailable
	}
	want := Permission{Tool: "manager.workspace", Target: query.Path, Reason: "inspect"}
	return m.useVolume(ctx, want, func(file *fileAccess) (string, error) {
		return file.storage.Inspect(ctx, file.target, query)
	})
}

func (m messenger) useVolume(ctx context.Context, want Permission, use func(*fileAccess) (string, error)) (string, error) {
	return m.authorize(ctx, want, func(m messenger) (string, error) {
		var file *fileAccess
		err := m.host.locked(func(r *Registry) error {
			file = m.file(r, want.Target, want.Tool == "manager.workspace")
			q := r.permission(m.permission)
			if file == nil || !file.attached || q == nil || q.Tool != want.Tool || q.State != "approved" || q.Actor != m.name || q.Target != want.Target ||
				q.Volume != file.source || q.Binding != file.binding || !m.inScope(q, file.process) || ctx.Err() != nil {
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
		return use(file)
	})
}
