package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"text/tabwriter"
	"time"

	"manager/runtime"
)

// Status includes idle registrations alongside the live Process identifiers.
// Satisfies: F2.5.
type actorStatus struct {
	Actor    string `json:"actor"`
	Identity string `json:"identity"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	Process  string `json:"process,omitempty"`
}

func (o options) ps(project string, r runtime.Registry) error {
	active := make(map[string]runtime.Process)
	for _, p := range r.Processes {
		if p.Status == "running" || p.Status == "starting" {
			active[p.Actor] = p
		}
	}
	rows := make([]actorStatus, 0, len(r.Actors))
	running, starting := 0, 0
	for _, name := range slices.Sorted(maps.Keys(r.Actors)) {
		a := r.Actors[name]
		row := actorStatus{name, a.Identity, a.Role, "idle", ""}
		if p, ok := active[name]; ok {
			row.Status, row.Process = p.Status, p.ID
			if p.Status == "starting" {
				starting++
			} else {
				running++
			}
		}
		rows = append(rows, row)
	}
	if o.json {
		return output(map[string]any{"project": project, "actors": rows, "revision": r.Revision})
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "PROJECT  %s\n\nACTOR\tIDENTITY\tROLE\tSTATUS\tPROCESS\n", project)
	for _, row := range rows {
		if row.Process == "" {
			row.Process = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", row.Actor, row.Identity, row.Role, row.Status, row.Process)
	}
	fmt.Fprintf(w, "\n%d registered, %d running, %d idle", len(rows), running, len(rows)-len(active))
	if starting != 0 {
		fmt.Fprintf(w, ", %d starting", starting)
	}
	fmt.Fprintln(w)
	return w.Flush()
}

func printPlan(project string, p runtime.Preview) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "PROJECT  %s    revision %d -> %d\n", project, p.Revision, p.Proposed)
	if p.Blocked != "" {
		fmt.Fprintln(w, "BLOCKED  No changes can be applied.")
	}
	for _, change := range p.Changes {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", change.Action, change.Kind, change.Name, change.Detail)
	}
	if len(p.Changes) == 0 && p.Blocked == "" {
		fmt.Fprintln(w, "No changes.")
	}
	w.Flush()
}

func resource[T any](items map[string]T, args []string) error {
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "list":
		return output(items)
	case len(args) == 2 && args[0] == "inspect":
		item, ok := items[args[1]]
		if !ok {
			return fmt.Errorf("unknown resource %q", args[1])
		}
		return output(item)
	default:
		return errors.New(usage)
	}
}

func (o options) show() error {
	p, err := o.project()
	if err != nil {
		return err
	}
	if o.action == "logs" {
		return o.logs(p.Dir)
	}
	r, err := runtime.Read(p.Dir)
	if err != nil {
		return err
	}
	switch o.action {
	case "role":
		return resource(r.Roles, o.args)
	case "identity":
		return resource(r.Identities, o.args)
	case "network":
		return resource(r.Networks, o.args)
	case "actor":
		return resource(r.Actors, o.args)
	case "process":
		records := make(map[string]runtime.Process, len(r.Processes))
		for _, proc := range r.Processes {
			records[proc.ID] = proc
		}
		return resource(records, o.args)
	case "ps", "list":
		if len(o.args) != 0 {
			return errors.New(usage)
		}
		if o.action == "ps" {
			return o.ps(p.Name, r)
		}
		return output(r)
	}
	if len(o.args) != 1 {
		return errors.New(usage)
	}
	name := o.args[0]
	a, ok := r.Actors[name]
	if !ok {
		return fmt.Errorf("unknown actor %q", name)
	}
	if o.action == "inspect" {
		return output(map[string]any{"project": p.Name, "name": name, "actor": a, "access": r.AccessFor(name), "revision": r.Revision, "process": r.Live(name)})
	}
	history := []runtime.Process{}
	for _, proc := range r.Processes {
		if proc.Actor == name {
			history = append(history, proc)
		}
	}
	return output(history)
}

// A log entry comes from recorded lifecycle metadata. Messages, skills,
// credentials and tool arguments are never logged.
// Satisfies: F2.6.
type event struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	ID     string    `json:"process"`
	Action string    `json:"event"`
}

func (o options) logs(home string) error {
	if len(o.args) > 1 {
		return errors.New(usage)
	}
	ctx, cancel := interrupt()
	defer cancel()
	seen := map[string]bool{}
	enc := json.NewEncoder(os.Stdout)
	for {
		r, err := runtime.Read(home)
		if err != nil {
			return err
		}
		if len(o.args) == 1 {
			if _, ok := r.Actors[o.args[0]]; !ok {
				return fmt.Errorf("unknown actor %q", o.args[0])
			}
		}
		var events []event
		for _, p := range r.Processes {
			if len(o.args) == 1 && p.Actor != o.args[0] {
				continue
			}
			if !seen[p.ID] {
				events = append(events, event{p.Started, p.Actor, p.ID, "start"})
				seen[p.ID] = true
			}
			if p.Ended != nil && !seen[p.ID+"/end"] {
				events = append(events, event{*p.Ended, p.Actor, p.ID, p.Status})
				seen[p.ID+"/end"] = true
			}
		}
		slices.SortStableFunc(events, func(a, b event) int { return a.At.Compare(b.At) })
		for _, e := range events {
			if o.json {
				err = enc.Encode(e)
			} else {
				_, err = fmt.Println(e.At.Format(time.RFC3339Nano), e.Actor, e.ID, e.Action)
			}
			if err != nil {
				return err
			}
		}
		if !o.follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(300 * time.Millisecond):
		}
	}
}
