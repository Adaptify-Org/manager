package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"text/tabwriter"
	"time"

	"manager/runtime"
)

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
	case "list":
		if len(o.args) != 0 {
			return errors.New(usage)
		}
		return output(r)
	}
	if len(o.args) != 1 {
		return errors.New(usage)
	}
	name := o.args[0]
	if _, ok := r.Actors[name]; !ok {
		return fmt.Errorf("unknown actor %q", name)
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
// Satisfies: F2.6, F2.17.
type event struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	ID     string    `json:"process"`
	Action string    `json:"event"`

	Permission string `json:"permission_id,omitempty"`
	Volume     string `json:"volume,omitempty"`
	Target     string `json:"target,omitempty"`
	Scope      string `json:"scope,omitempty"`

	RequestID string `json:"request_id,omitempty"`
	From      string `json:"from,omitempty"`
	ParentID  string `json:"parent_id,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Count     int    `json:"count,omitempty"`
	Tokens    *int64 `json:"tokens,omitempty"`
}

func (o options) logs(home string) error {
	if len(o.args) > 1 {
		return errors.New(usage)
	}
	ctx, cancel := interrupt()
	defer cancel()
	seen := map[string]bool{}
	counts := map[string]int{}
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
			if seen[p.ID+"/end"] {
				continue
			}
			e := event{At: p.Started, Actor: p.Actor, ID: p.ID, Action: "start", RequestID: p.RequestID}
			if !seen[p.ID] {
				e.From, e.ParentID = p.From, p.ParentID
				events = append(events, e)
				seen[p.ID] = true
			}
			for _, q := range p.Permissions {
				for _, update := range permissionEvents(q) {
					key := q.ID + "/" + update.Action
					if !seen[key] {
						events = append(events, update)
						seen[key] = true
					}
				}
			}
			// A count is observed at the poll or at completion. Exact
			// invocation timestamps are not stored in Process history.
			if u := p.Usage; u != nil {
				for _, tool := range []string{"manager.list", "manager.send", "manager.request", "manager.read", "manager.workspace"} {
					key := p.ID + "/" + tool
					if n := u.Tools[tool]; n > counts[key] {
						call := event{At: time.Now().UTC(), Actor: p.Actor, ID: p.ID, Action: "tool_calls", RequestID: p.RequestID, Tool: tool, Count: n}
						if p.Ended != nil {
							call.At = *p.Ended
						}
						events = append(events, call)
						counts[key] = n
					}
				}
			}
			if p.Ended != nil {
				e.At, e.Action, e.From, e.ParentID = *p.Ended, p.Status, "", ""
				e.Tokens = p.Usage.Total()
				events = append(events, e)
				seen[p.ID+"/end"] = true
			}
		}
		slices.SortStableFunc(events, func(a, b event) int { return a.At.Compare(b.At) })
		for _, e := range events {
			if o.json {
				err = enc.Encode(e)
			} else {
				line := fmt.Sprint(e.At.Format(time.RFC3339Nano), " ", e.Actor, " ", e.ID, " ", e.Action)
				if e.From != "" {
					line += " from=" + e.From + " parent=" + e.ParentID
				}
				if e.Permission != "" {
					line += " " + e.Permission + " " + e.Tool + " to=" + e.Target
					if e.Volume != "" {
						line += " volume=" + e.Volume
					}
					if e.Scope != "" {
						line += " scope=" + e.Scope
					}
				}
				if e.Tool != "" && e.Permission == "" {
					line += fmt.Sprintf(" %s=%d", e.Tool, e.Count)
				}
				if e.Tokens != nil {
					line += " tokens=" + number(e.Tokens)
				}
				_, err = fmt.Println(line)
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
