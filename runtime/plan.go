package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"manager/agent"
	"manager/internal/project"
)

// Preview describes a proposed application, including changes to effective grants.
// Satisfies: F2.3.
type Preview struct {
	Revision uint64   `json:"revision"`
	Proposed uint64   `json:"proposed"`
	Changes  []Change `json:"changes"`
	Blocked  string   `json:"blocked,omitempty"`
}

// Change names one registration, execution or capability affected by up.
type Change struct {
	Action string `json:"action"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

// Read returns an atomic snapshot without creating the home, repairing the
// registry, writing locks or contacting the worker. A free lease means exit.
func Read(home string) (Registry, error) {
	return readSnapshot(home, false)
}

// ReadStatus lets ps observe a slow Docker Agent launch. The launcher
// holds the registry lock and has already saved the starting reservation
// by atomic rename. Never probe leases while a writer owns that lock.
// Satisfies: S2.7.1.
func ReadStatus(home string) (Registry, error) {
	return readSnapshot(home, true)
}

func readSnapshot(home string, showStarting bool) (Registry, error) {
	if home == "" {
		return Registry{}, errors.New("empty project directory")
	}
	if err := project.CheckHome(home); errors.Is(err, os.ErrNotExist) {
		return Registry{Team: agent.NewTeam(), Processes: []Process{}}, nil
	} else if err != nil {
		return Registry{}, err
	}
	// Serialize lease probes with starts and stops. A brief shared lease
	// must never make a concurrent start think another worker owns it.
	h := Host{home: home}
	lock, err := os.Open(filepath.Join(home, "registry.lock"))
	if err == nil {
		defer lock.Close()
		if showStarting {
			err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
			if errors.Is(err, syscall.EWOULDBLOCK) {
				r, readErr := h.read()
				if readErr != nil {
					return Registry{}, readErr
				}
				for _, p := range r.Processes {
					if p.Status == "starting" && p.Resident() {
						return *r, nil
					}
				}
			}
		}
		if !showStarting || errors.Is(err, syscall.EWOULDBLOCK) {
			err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH)
		}
		if err != nil {
			return Registry{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Registry{}, err
	}
	r, err := h.read()
	if err != nil {
		return Registry{}, err
	}
	for i := range r.Processes {
		p := &r.Processes[i]
		if !p.active() {
			continue
		}
		f, err := os.Open(filepath.Join(home, p.leaseName()+".lease"))
		if errors.Is(err, os.ErrNotExist) {
			r.stopExchange(p)
			p.finish("exited")
			continue
		}
		if err != nil {
			return Registry{}, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		f.Close()
		if err == nil {
			// Release the pinned counterpart before finish clears our side.
			r.stopExchange(p)
			p.finish("exited")
		} else if !errors.Is(err, syscall.EWOULDBLOCK) {
			return Registry{}, err
		}
	}
	return *r, nil
}

// Match the representation persisted by save, including omitted empty fields.
func same(a, b any) bool {
	x, err := json.Marshal(a)
	y, other := json.Marshal(b)
	return err == nil && other == nil && bytes.Equal(x, y)
}

func (p *Preview) add(action, kind, name, detail string) {
	p.Changes = append(p.Changes, Change{action, kind, name, detail})
}

func registrations[T any](p *Preview, kind string, before, after map[string]T) {
	for _, name := range slices.Sorted(maps.Keys(after)) {
		v, found := before[name]
		if !found {
			p.add("register", kind, name, "")
		} else if !same(v, after[name]) {
			p.add("update", kind, name, "")
		}
	}
}

func grants(t agent.Team, name string) map[string]bool {
	result := map[string]bool{}
	a, ok := t.Actors[name]
	if !ok {
		return result
	}
	for _, permission := range a.Agent.Permissions {
		if slices.Contains(t.Roles[a.Role].Permissions, permission) {
			result[permission] = true
		}
	}
	access := t.AccessFor(name)
	for _, v := range a.Volumes {
		result["volume:"+v] = true
	}
	for skill := range access.Skills {
		result["skill:"+skill] = true
	}
	for service, tools := range access.MCP {
		for _, tool := range tools {
			result["mcp:"+service+"."+tool] = true
		}
	}
	return result
}

// Plan compares the desired team with the registered team and each running
// snapshot. A blocked application returns its proposed diff and an error.
func (r Registry) Plan(c agent.Compose, expected *uint64) (Preview, error) {
	next, err := r.prepare(c, expected)
	result := Preview{Revision: r.Revision, Proposed: next.Revision, Changes: []Change{}}
	if err != nil {
		result.Blocked = err.Error()
		if next.Revision == r.Revision {
			return result, err
		}
	}
	registrations(&result, "identity", r.Identities, next.Identities)
	registrations(&result, "role", r.Roles, next.Roles)
	registrations(&result, "assignment", r.Assignments, next.Assignments)
	registrations(&result, "network", r.Networks, next.Networks)
	registrations(&result, "actor", r.Actors, next.Actors)
	if !same(r.Limits, next.Limits) {
		detail, _ := json.Marshal(next.Limits)
		result.add("update", "limits", "project", string(detail))
	}
	running := map[string][]Process{}
	for _, p := range r.Processes {
		if p.active() {
			running[p.Actor] = append(running[p.Actor], p)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(next.Actors)) {
		old, now := grants(r.Team, name), grants(next.Team, name)
		for _, grant := range slices.Sorted(maps.Keys(old)) {
			if !now[grant] {
				result.add("revoke", "access", name, grant)
			}
		}
		for _, grant := range slices.Sorted(maps.Keys(now)) {
			if !old[grant] {
				result.add("grant", "access", name, grant)
			}
		}
		for _, live := range running[name] {
			a := next.Actors[name]
			// A reply task intentionally runs without its usual tool grants.
			access := live.Access
			if live.From != "" {
				access = r.AccessFor(name)
			}
			if !same(live.Definition, a) || live.Brief != next.Roles[a.Role].Brief || !same(access, next.AccessFor(name)) {
				result.add("restart needed", "actor", name, fmt.Sprintf("running revision %d", live.Revision))
			}
		}
	}
	for _, name := range c.Start {
		if worker := r.worker(name); worker != nil {
			result.add("keep", "process", name, worker.ID)
		} else if r.busy(name) {
			err = errors.Join(err, fmt.Errorf("%s is running a task", name))
			result.Blocked = err.Error()
		} else {
			result.add("start", "process", name, "")
		}
	}
	return result, err
}
