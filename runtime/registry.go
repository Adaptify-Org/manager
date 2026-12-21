// Package runtime provides a single-machine registry and Process supervisor
// for macOS and Linux. Each command reopens the same private state directory.
// Satisfies: F1.2, F1.12, F1.13, F1.14, F1.15.
package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"time"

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
	Wake     map[string]bool `json:"wake,omitempty"`
	Revision uint64          `json:"revision"`
	agent.Team
	Processes []Process `json:"processes"`
}

// Live returns the most recently started active Process, if any.
func (r Registry) Live(name string) *Process {
	return r.live(name, "")
}

func (r Registry) live(name, id string) *Process {
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := &r.Processes[i]
		if p.Actor == name && p.active() && (id == "" || p.ID == id) {
			return p
		}
	}
	return nil
}

// nextSlot finds the first hole without allocating the configured maximum.
// Callers repeat the check under the registry lock before reserving it.
func (r Registry) nextSlot(name string) (int, bool) {
	used := make(map[int]bool)
	for _, p := range r.Processes {
		if p.Actor == name && p.active() && !p.Resident() {
			used[p.Slot] = true
		}
	}
	slot := 0
	for used[slot] {
		slot++
	}
	return slot, slot < r.Actors[name].Capacity()
}

// earlier holds the names a registry an earlier build wrote, before a
// runner became an instance. Each is read only where its new name is
// unset, and the next save writes the new name, so the old one goes.
// The old names are read here, not by methods on Actor, Process or
// Permission, because a method that decodes JSON passes to any struct
// that embeds its type and would hide that struct's other fields.
type earlier struct {
	Actors map[string]struct {
		Instances bool `json:"runner_instances"`
	} `json:"actors"`
	Processes []struct {
		InstanceID string `json:"runner_id"`
		Definition struct {
			Instances bool `json:"runner_instances"`
		} `json:"definition"`
		Permissions []struct {
			InstanceID string `json:"runner_id"`
		} `json:"permissions"`
	} `json:"processes"`
}

// readEarlier fills each new name from its old one in the same data. Both
// decodes read the same lists, so their entries pair by index.
func (r *Registry) readEarlier(data []byte) error {
	var old earlier
	if err := json.Unmarshal(data, &old); err != nil {
		return err
	}
	for name, o := range old.Actors {
		if a, ok := r.Actors[name]; ok && o.Instances {
			a.Instances = true
			r.Actors[name] = a
		}
	}
	for i, o := range old.Processes {
		p := &r.Processes[i]
		if p.InstanceID == "" {
			p.InstanceID = o.InstanceID
		}
		p.Definition.Instances = p.Definition.Instances || o.Definition.Instances
		for j, q := range o.Permissions {
			if p.Permissions[j].InstanceID == "" {
				p.Permissions[j].InstanceID = q.InstanceID
			}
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
	if err := r.readEarlier(data); err != nil {
		return nil, fmt.Errorf("read registry: %w", err)
	}
	if r.Actors == nil || r.Roles == nil || r.Identities == nil || r.Assignments == nil || r.Networks == nil || r.Processes == nil {
		return nil, errors.New("incomplete registry")
	}
	if err := (agent.Compose{Version: 1, Team: r.Team}).Validate(); err != nil {
		return nil, fmt.Errorf("invalid registry: %w", err)
	}
	active := make(map[string]bool)
	instances := make(map[string]bool)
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
			if p.InstanceID != "" {
				if instances[p.InstanceID] || !workspacePattern.MatchString(p.InstanceID) || p.RequestID == "" {
					return nil, errors.New("invalid or duplicate instance")
				}
				instances[p.InstanceID] = true
			}
			if p.Slot < 0 || p.Slot >= r.Actors[p.Actor].Capacity() || (p.Slot > 0 && p.RequestID == "") {
				return nil, fmt.Errorf("invalid slot for %s", p.Actor)
			}
			if active[p.leaseName()] {
				return nil, fmt.Errorf("multiple reservations for %s", p.Actor)
			}
			active[p.leaseName()] = true
		case "failed", "stopped", "exited", "succeeded":
		default:
			return nil, fmt.Errorf("invalid process status %q", p.Status)
		}
	}
	for i := range r.Processes {
		r.Processes[i].expirePermissions(time.Now().UTC())
	}
	return r, nil
}

// Commit under a stable lock file. Renaming a locked registry file itself
// would let another client acquire a lock on the replacement inode.
func (h *Host) save(r *Registry) error {
	return h.saveJSON("registry.json", r)
}

func (h *Host) saveJSON(name string, value any) error {
	f, err := os.CreateTemp(h.home, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(value); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(h.home, name)); err != nil {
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
	return h.withLock(syscall.LOCK_EX, fn)
}

func (h *Host) withLock(mode int, fn func(*Registry) error) error {
	f, err := os.OpenFile(filepath.Join(h.home, "registry.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), mode); err != nil {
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

// Reconcile recovers abandoned leases without waiting behind a foreground
// command. An idle project can be skipped until its registry changes.
// Satisfies: F2.11.
func (h *Host) Reconcile() (idle bool, err error) {
	err = h.withLock(syscall.LOCK_EX|syscall.LOCK_NB, func(r *Registry) error {
		for _, p := range r.Processes {
			if p.active() {
				return nil
			}
		}
		idle = true
		return nil
	})
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return idle, err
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
		if p.Slot >= a.Capacity() {
			conflicts = append(conflicts, fmt.Errorf("wait for %s to finish before reducing concurrency for %s", p.ID, p.Actor))
			continue
		}
		if p.Resident() && a.Agent.EffectiveWorkflow() != p.Definition.Agent.EffectiveWorkflow() {
			conflicts = append(conflicts, fmt.Errorf("stop %s before changing its workflow", p.Actor))
		}
		if p.Resident() && (a.Lifetime() != p.Definition.Lifetime() || a.Timeout != p.Definition.Timeout) {
			conflicts = append(conflicts, fmt.Errorf("stop %s before changing its strategy", p.Actor))
		}
		if a.Identity != p.Definition.Identity || a.Role != p.Definition.Role ||
			!same(a.Volumes, p.Definition.Volumes) || !same(a.Agent.Volumes, p.Definition.Agent.Volumes) ||
			a.Connection != p.Definition.Connection || a.Agent.Driver != p.Definition.Agent.Driver || a.Agent.Model != p.Definition.Agent.Model ||
			(p.From == "" && !same(r.AccessFor(p.Actor), p.Access)) ||
			(p.From != "" && !same(r.AccessFor(p.Actor), before.AccessFor(p.Actor))) {
			conflicts = append(conflicts, fmt.Errorf("stop %s before changing its binding or access", p.Actor))
		}
	}
	return r, errors.Join(conflicts...)
}
