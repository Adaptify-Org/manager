// Package runtime provides a single-machine registry and Process supervisor
// for macOS and Linux. Each command reopens the same private state directory.
// Satisfies: F1.2, F1.12, F1.13, F1.14.
package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"syscall"

	"manager/agent"
	"manager/internal/project"
)

// Host uses a worker executable that dispatches "__worker" to ServeWorker.
type Host struct {
	home       string
	executable string
}

// Open uses a private directory owned by the current user. The directory
// contains local control sockets and snapshots, never provider credentials.
func Open(home, executable string) (*Host, error) {
	if home == "" || !filepath.IsAbs(executable) {
		return nil, errors.New("need a home directory and absolute worker executable")
	}
	dir, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := project.CheckHome(dir); err != nil {
		return nil, err
	}
	return &Host{home: dir, executable: executable}, nil
}

// Registry describes one committed revision and all recorded starts.
type Registry struct {
	Revision uint64 `json:"revision"`
	agent.Team
	Processes []Process `json:"processes"`
}

// Live locates the active reservation of a registered Actor, if any.
func (r Registry) Live(name string) *Process {
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := &r.Processes[i]
		if p.Actor == name && p.active() {
			return p
		}
	}
	return nil
}

func (h *Host) read() (*Registry, error) {
	data, err := os.ReadFile(filepath.Join(h.home, "registry.json"))
	if errors.Is(err, os.ErrNotExist) {
		return &Registry{Team: agent.NewTeam(), Processes: []Process{}}, nil
	}
	if err != nil {
		return nil, err
	}
	r := new(Registry)
	if err := json.Unmarshal(data, r); err != nil {
		return nil, fmt.Errorf("read registry: %w", err)
	}
	if r.Actors == nil || r.Roles == nil || r.Identities == nil || r.Assignments == nil || r.Networks == nil || r.Processes == nil {
		return nil, errors.New("incomplete registry")
	}
	if err := (agent.Compose{Version: 1, Team: r.Team}).Validate(); err != nil {
		return nil, fmt.Errorf("invalid registry: %w", err)
	}
	active := make(map[string]bool)
	requests := make(map[string]bool)
	for _, p := range r.Processes {
		if p.RequestID != "" {
			if requests[p.RequestID] || !requestID.MatchString(p.RequestID) {
				return nil, errors.New("invalid or duplicate task ID")
			}
			requests[p.RequestID] = true
		}
		if _, ok := r.Actors[p.Actor]; !ok || !idPattern.MatchString(p.ID) {
			return nil, errors.New("invalid process record")
		}
		switch p.Status {
		case "starting", "running":
			if active[p.Actor] {
				return nil, fmt.Errorf("multiple reservations for %s", p.Actor)
			}
			active[p.Actor] = true
		case "failed", "stopped", "exited", "succeeded":
		default:
			return nil, fmt.Errorf("invalid process status %q", p.Status)
		}
	}
	return r, nil
}

// Commit under a stable lock file. Renaming a locked registry file itself
// would let another client acquire a lock on the replacement inode.
func (h *Host) save(r *Registry) error {
	f, err := os.CreateTemp(h.home, ".registry-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(r); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(h.home, "registry.json")); err != nil {
		return err
	}
	dir, err := os.Open(h.home)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (h *Host) locked(fn func(*Registry) error) error {
	f, err := os.OpenFile(filepath.Join(h.home, "registry.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	r, err := h.read()
	if err != nil {
		return err
	}
	if err := h.recover(r); err != nil {
		return err
	}
	return fn(r)
}

// Snapshot reconciles interrupted starts and exits before returning a copy.
func (h *Host) Snapshot() (Registry, error) {
	var result Registry
	err := h.locked(func(r *Registry) error { result = *r; return nil })
	return result, err
}

// Apply registers a complete Compose document. Missing names are preserved.
// An optional expected revision makes read-modify-write edits conditional.
func (h *Host) Apply(c agent.Compose, expected *uint64) (uint64, error) {
	var revision uint64
	err := h.locked(func(r *Registry) error {
		if err := h.apply(r, c, expected); err != nil {
			return err
		}
		revision = r.Revision
		return nil
	})
	return revision, err
}

func (h *Host) apply(r *Registry, c agent.Compose, expected *uint64) error {
	next, err := r.prepare(c, expected)
	if err != nil || next.Revision == r.Revision {
		return err
	}
	if err := h.save(&next); err != nil {
		return err
	}
	*r = next
	return nil
}

// Use the very same validation and merge for previews and committed writes.
func (r Registry) prepare(c agent.Compose, expected *uint64) (Registry, error) {
	if expected != nil && *expected != r.Revision {
		return r, fmt.Errorf("stale revision %d, current revision is %d", *expected, r.Revision)
	}
	if err := c.Validate(); err != nil {
		return r, err
	}
	before := r.Team
	r.Team = agent.Team{
		Limits: before.Limits,
		Roles:  maps.Clone(r.Roles), Identities: maps.Clone(r.Identities),
		Networks: maps.Clone(r.Networks), Assignments: maps.Clone(r.Assignments),
		Actors: maps.Clone(r.Actors),
	}
	if c.Limits != nil {
		r.Limits = c.Limits
	}
	maps.Copy(r.Roles, c.Roles)
	maps.Copy(r.Identities, c.Identities)
	maps.Copy(r.Networks, c.Networks)
	maps.Copy(r.Assignments, c.Assignments)
	maps.Copy(r.Actors, c.Actors)
	// Revalidate preserved Actors against the resulting assignments.
	if err := (agent.Compose{Version: 1, Team: r.Team}).Validate(); err != nil {
		return r, err
	}
	if same(before, r.Team) {
		return r, nil
	}
	r.Revision++
	var conflicts []error
	for _, p := range r.Processes {
		if !p.active() {
			continue
		}
		a := r.Actors[p.Actor]
		if a.Identity != p.Definition.Identity || a.Role != p.Definition.Role ||
			!same(a.Connection, p.Definition.Connection) || a.Agent.Driver != p.Definition.Agent.Driver ||
			(p.From == "" && !same(r.AccessFor(p.Actor), p.Access)) ||
			(p.From != "" && !same(r.AccessFor(p.Actor), before.AccessFor(p.Actor))) {
			conflicts = append(conflicts, fmt.Errorf("stop %s before changing its binding or access", p.Actor))
		}
	}
	return r, errors.Join(conflicts...)
}
