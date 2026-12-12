// Package daemon monitors local Manager projects for lost Process leases.
// It never loads provider bindings or resubmits requests.
// Satisfies: F2.11.
package daemon

import (
	"errors"
	"os"
	"path/filepath"

	"manager/internal/project"
	"manager/runtime"
)

// Idle registries are atomically replaced on a write. Retain only file
// identities between passes, never Actor definitions or task histories.
type monitor struct {
	home string
	exe  string
	idle map[string]os.FileInfo
}

func (m *monitor) sweep() Status {
	status := Status{State: "running", PID: os.Getpid()}
	projects, err := project.Discover(m.home)
	if err != nil {
		status.Problems++
	}
	next := make(map[string]os.FileInfo)
	for _, p := range projects {
		file, err := os.Lstat(filepath.Join(p.Dir, "registry.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		status.Projects++
		if err != nil || !file.Mode().IsRegular() {
			status.Problems++
			continue
		}
		if old := m.idle[p.ID]; old != nil && os.SameFile(old, file) && old.ModTime() == file.ModTime() && old.Size() == file.Size() {
			next[p.ID] = file
			continue
		}
		host, err := runtime.Open(p.Dir, m.exe)
		if err != nil {
			status.Problems++
			continue
		}
		idle, err := host.Reconcile()
		if err != nil {
			status.Problems++
		} else if idle {
			next[p.ID] = file
		}
	}
	m.idle = next
	return status
}
