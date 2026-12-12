package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"manager/internal/project"
	"manager/runtime"
)

// A project view includes idle Actors. A host view defaults to running
// Processes and identifies the project on each row.
// Satisfies: F2.5, F2.7.
type actorStatus struct {
	Project   string `json:"project,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	Actor     string `json:"actor"`
	Identity  string `json:"identity"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	Process   string `json:"process,omitempty"`
}

type psOptions struct {
	global, all, quiet bool
	filters            map[string][]string
}

func (o *psOptions) addFilter(expr string) error {
	key, value, _ := strings.Cut(expr, "=")
	if value == "" {
		return errors.New("expected field=value")
	}
	switch key {
	case "project", "actor", "identity", "role":
	case "status":
		if value != "running" && value != "starting" && value != "idle" {
			return errors.New("expected running, starting or idle")
		}
	default:
		return fmt.Errorf("unknown status field %q", key)
	}
	if o.filters == nil {
		o.filters = make(map[string][]string)
	}
	o.filters[key] = append(o.filters[key], value)
	return nil
}

// Repeated values for one field are alternatives. Different fields must
// all match. An explicit status filter replaces the running-only default.
func (o psOptions) matches(row actorStatus) bool {
	match := func(key, value string) bool {
		return len(o.filters[key]) == 0 || slices.Contains(o.filters[key], value)
	}
	if o.global && !o.all && len(o.filters["status"]) == 0 && row.Status != "running" {
		return false
	}
	return match("project", row.Project) && match("actor", row.Actor) &&
		match("role", row.Role) && match("identity", row.Identity) && match("status", row.Status)
}

func (o psOptions) rows(p project.Project, r runtime.Registry) []actorStatus {
	active := make(map[string]runtime.Process)
	for _, proc := range r.Processes {
		if proc.Status == "running" || proc.Status == "starting" {
			active[proc.Actor] = proc
		}
	}
	rows := make([]actorStatus, 0, len(r.Actors))
	for _, name := range slices.Sorted(maps.Keys(r.Actors)) {
		a := r.Actors[name]
		row := actorStatus{Project: p.Name, ProjectID: p.ID, Actor: name, Identity: a.Identity, Role: a.Role, Status: "idle"}
		if proc, ok := active[name]; ok {
			row.Status, row.Process = proc.Status, proc.ID
		}
		if o.matches(row) {
			if !o.global {
				row.Project, row.ProjectID = "", "" // keep the project JSON envelope
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func (o options) ps() error {
	if !o.global {
		p, err := o.project()
		if err != nil {
			return err
		}
		r, err := runtime.Read(p.Dir)
		if err != nil {
			return err
		}
		rows := o.rows(p, r)
		if o.json {
			return output(map[string]any{"project": p.Name, "actors": rows, "revision": r.Revision})
		}
		return o.printRows(p.Name, rows)
	}

	home, err := managerHome()
	if err != nil {
		return err
	}
	projects, problems := project.Discover(home)
	rows := []actorStatus{}
	for _, p := range projects {
		r, err := runtime.Read(p.Dir)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("project %s: %w", p.ID, err))
			continue
		}
		rows = append(rows, o.rows(p, r)...)
	}
	// Keep healthy projects visible, but signal an incomplete inventory.
	if o.json {
		return errors.Join(problems, output(map[string]any{"actors": rows}))
	}
	return errors.Join(problems, o.printRows("", rows))
}

func (o psOptions) printRows(name string, rows []actorStatus) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if o.quiet {
		for _, row := range rows {
			if row.Process != "" {
				fmt.Fprintln(w, row.Process)
			}
		}
		return w.Flush()
	}
	names := make(map[string]string)
	if o.global {
		for _, row := range rows {
			if id, seen := names[row.Project]; seen && id != row.ProjectID {
				names[row.Project] = ""
			} else {
				names[row.Project] = row.ProjectID
			}
		}
		fmt.Fprint(w, "PROJECT\t")
	} else {
		fmt.Fprintf(w, "PROJECT  %s\n\n", name)
	}
	fmt.Fprintln(w, "ACTOR\tIDENTITY\tROLE\tSTATUS\tPROCESS")
	running, starting := 0, 0
	for _, row := range rows {
		if o.global {
			if names[row.Project] == "" {
				row.Project += "@" + row.ProjectID
			}
			fmt.Fprintf(w, "%s\t", row.Project)
		}
		switch row.Status {
		case "running":
			running++
		case "starting":
			starting++
		default:
			row.Process = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", row.Actor, row.Identity, row.Role, row.Status, row.Process)
	}
	if o.global && !o.all && len(o.filters["status"]) == 0 {
		fmt.Fprintf(w, "\n%d running\n", running)
		if running == 0 && len(o.filters) == 0 {
			fmt.Fprintln(w, "Use manager ps -a to include idle Actors.")
		}
	} else {
		fmt.Fprintf(w, "\n%d registered, %d running, %d idle", len(rows), running, len(rows)-running-starting)
		if starting != 0 {
			fmt.Fprintf(w, ", %d starting", starting)
		}
		fmt.Fprintln(w)
	}
	return w.Flush()
}
