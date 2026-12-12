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

type viewOptions struct {
	global, all, quiet bool
	filters            map[string][]string
}

func (o *options) addFilter(expr string) error {
	key, value, _ := strings.Cut(expr, "=")
	if value == "" {
		return errors.New("expected field=value")
	}
	switch key {
	case "project", "project_id", "actor", "identity", "role", "process":
	case "driver", "model", "connection", "from", "parent_id", "request_id", "session":
		if o.action != "stats" {
			return fmt.Errorf("%s is a stats filter", key)
		}
	case "status":
		allowed := []string{"running", "starting", "idle"}
		if o.action == "stats" {
			allowed = []string{"running", "starting", "succeeded", "failed", "exited", "stopped"}
		}
		if !slices.Contains(allowed, value) {
			return errors.New("expected one of " + strings.Join(allowed, ", "))
		}
	default:
		return fmt.Errorf("unknown %s field %q", o.action, key)
	}
	if o.filters == nil {
		o.filters = make(map[string][]string)
	}
	o.filters[key] = append(o.filters[key], value)
	return nil
}

// Repeated values for one field are alternatives. Different fields must
// all match.
func (o viewOptions) match(key, value string) bool {
	return len(o.filters[key]) == 0 || slices.Contains(o.filters[key], value)
}

func (o viewOptions) matches(row actorStatus) bool {
	return o.match("project", row.Project) && o.match("project_id", row.ProjectID) && o.match("actor", row.Actor) &&
		o.match("role", row.Role) && o.match("identity", row.Identity) && o.match("status", row.Status) && o.match("process", row.Process)
}

func (o viewOptions) runningOnly() bool {
	return o.global && !o.all && len(o.filters["status"]) == 0
}

func (o viewOptions) rows(p project.Project, r runtime.Registry) []actorStatus {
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
		if (!o.runningOnly() || row.Status == "running") && o.matches(row) {
			if !o.global {
				row.Project, row.ProjectID = "", "" // keep the project JSON envelope
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func (o options) ps() error {
	rows := []actorStatus{}
	var name string
	var revision uint64
	problems := o.snapshots(func(p project.Project, r runtime.Registry) {
		name, revision = p.Name, r.Revision
		rows = append(rows, o.rows(p, r)...)
	})
	if !o.global && problems != nil {
		return problems
	}
	// Keep healthy projects visible, but signal an incomplete inventory.
	if o.json {
		if !o.global {
			return output(map[string]any{"project": name, "actors": rows, "revision": revision})
		}
		return errors.Join(problems, output(map[string]any{"actors": rows}))
	}
	return errors.Join(problems, o.printRows(name, rows))
}

func (o options) snapshots(visit func(project.Project, runtime.Registry)) error {
	if !o.global {
		p, err := o.project()
		if err != nil {
			return err
		}
		r, err := runtime.Read(p.Dir)
		if err == nil {
			visit(p, r)
		}
		return err
	}

	home, err := managerHome()
	if err != nil {
		return err
	}
	projects, problems := project.Discover(home)
	for _, p := range projects {
		r, err := runtime.Read(p.Dir)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("project %s: %w", p.ID, err))
			continue
		}
		visit(p, r)
	}
	return problems
}

// Display a registry ID only when the visible project name is ambiguous.
type projectNames map[string]string

func (names projectNames) add(name, id string) {
	if previous, seen := names[name]; seen && previous != id {
		names[name] = ""
	} else {
		names[name] = id
	}
}

func (names projectNames) label(name, id string) string {
	if names[name] == "" && id != "" {
		return name + "@" + id
	}
	return name
}

func (o viewOptions) printRows(name string, rows []actorStatus) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if o.quiet {
		for _, row := range rows {
			if row.Process != "" {
				fmt.Fprintln(w, row.Process)
			}
		}
		return w.Flush()
	}
	names := projectNames{}
	if o.global {
		for _, row := range rows {
			names.add(row.Project, row.ProjectID)
		}
		fmt.Fprint(w, "PROJECT\t")
	} else {
		fmt.Fprintf(w, "PROJECT  %s\n\n", name)
	}
	fmt.Fprintln(w, "ACTOR\tIDENTITY\tROLE\tSTATUS\tPROCESS")
	running, starting := 0, 0
	for _, row := range rows {
		if o.global {
			fmt.Fprintf(w, "%s\t", names.label(row.Project, row.ProjectID))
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
	if o.runningOnly() {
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
