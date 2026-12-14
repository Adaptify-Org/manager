package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"manager/internal/project"
	"manager/runtime"
)

// An archive is a visibility preference for one idle project snapshot.
// A new revision or Process invalidates it even if the command that wrote
// the registry predates this feature. History and bindings stay in place.
// Satisfies: F2.12.
func archiveKey(r runtime.Registry) string {
	var last string
	if n := len(r.Processes); n != 0 {
		last = r.Processes[n-1].ID
	}
	return fmt.Sprintf("manager-ps-v1 %d %d %s\n", r.Revision, len(r.Processes), last)
}

func archiveState(p project.Project, r runtime.Registry, sessions map[string][]string) (bool, error) {
	if len(sessions) > 0 {
		return false, nil
	}
	for _, proc := range r.Processes {
		if proc.Status == "running" || proc.Status == "starting" {
			return false, nil
		}
	}
	f, err := os.OpenFile(filepath.Join(p.Dir, "ps.archive"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil {
		return false, err
	}
	if !strings.HasPrefix(string(data), "manager-ps-v1 ") {
		return false, errors.New("unrecognized ps.archive file")
	}
	return string(data) == archiveKey(r), nil
}

func selectProject(target string) (project.Project, error) {
	home, err := managerHome()
	if err != nil {
		return project.Project{}, err
	}
	projects, err := project.Discover(home)
	if err != nil {
		return project.Project{}, err
	}
	var match project.Project
	for _, p := range projects {
		if target != p.ID && target != p.Name && target != p.Display() && target != p.Display()+"@"+p.ID {
			continue
		}
		if _, err := os.Lstat(filepath.Join(p.Dir, "registry.json")); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return project.Project{}, err
		}
		if match.ID != "" {
			return project.Project{}, fmt.Errorf("ambiguous project %q, use a project_id from manager ps -a --json", target)
		}
		match = p
	}
	if match.ID == "" {
		return match, fmt.Errorf("unknown project %q, see manager ps -a", target)
	}
	return match, nil
}

func (o options) rename() error {
	p, err := selectProject(o.args[0])
	if err != nil {
		return err
	}
	label := o.args[1]
	if err := p.SetLabel(label); err != nil {
		return err
	}
	if o.json {
		return output(map[string]any{"project": p.Name, "project_id": p.ID, "display_name": label})
	}
	fmt.Printf("%s now displays as %s\n", p.Name, label)
	return nil
}

func (o options) archive() error {
	p, err := selectProject(o.args[0])
	if err != nil {
		return err
	}
	r, err := runtime.Read(p.Dir)
	if err != nil {
		return err
	}
	sessions, err := openSessions(p.Dir)
	if err != nil {
		return err
	}
	archived, err := archiveState(p, r, sessions)
	if err != nil {
		return err
	}
	file := filepath.Join(p.Dir, "ps.archive")
	switch o.action {
	case "archive":
		if len(sessions) != 0 {
			return errors.New("project has an open session")
		}
		for _, proc := range r.Processes {
			if proc.Status == "running" || proc.Status == "starting" {
				if proc.Resident() {
					return fmt.Errorf("%s is online, finish active tasks and run manager stop %s in this project", proc.Actor, proc.Actor)
				}
				return fmt.Errorf("%s is active, finish or stop Process %s before archiving", proc.Actor, proc.ID)
			}
		}
		if !archived {
			f, err := os.CreateTemp(p.Dir, ".ps-archive-*")
			if err != nil {
				return err
			}
			defer os.Remove(f.Name())
			_, err = f.WriteString(archiveKey(r))
			if err := errors.Join(err, f.Close()); err != nil {
				return err
			}
			if err := os.Rename(f.Name(), file); err != nil {
				return err
			}
		}
	case "restore":
		if archived {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if o.json {
		return output(map[string]any{"project": p.Name, "project_id": p.ID, "archived": o.action == "archive", "agents": len(r.Actors)})
	}
	fmt.Printf("%sd %s (%d agents)\n", o.action, p.Display(), len(r.Actors))
	return nil
}
