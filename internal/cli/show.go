package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"text/tabwriter"
	"time"

	"manager/internal/driver"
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

// Strip the private grant fingerprint from an output-only snapshot.
func hideAccountBindings(r runtime.Registry) {
	for i := range r.Processes {
		r.Processes[i].AccountBinding = ""
	}
}

func (o options) show() error {
	p, err := o.project()
	if err != nil {
		return err
	}
	r, err := runtime.Read(p.Dir)
	if err != nil {
		return err
	}
	hideAccountBindings(r)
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
// Satisfies: F2.6, F2.17, S2.6.1.
type event struct {
	InstanceID string `json:"instance_id,omitempty"`
	Project    string `json:"project,omitempty"`
	ProjectID  string `json:"project_id,omitempty"`

	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	ID     string    `json:"process"`
	Action string    `json:"event"`

	Permission string `json:"permission_id,omitempty"`
	Volume     string `json:"volume,omitempty"`
	Target     string `json:"target,omitempty"`
	Scope      string `json:"scope,omitempty"`

	// Account and Model name what ran the task, on its start and its end.
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"`

	CostUSD   *float64      `json:"estimated_cost_usd,omitempty"`
	Failure   string        `json:"error,omitempty"`
	Cause     *driver.Cause `json:"cause,omitempty"`
	RequestID string        `json:"request_id,omitempty"`
	From      string        `json:"from,omitempty"`
	ParentID  string        `json:"parent_id,omitempty"`
	Tool      string        `json:"tool,omitempty"`
	Count     int           `json:"count,omitempty"`
	Tokens    *int64        `json:"tokens,omitempty"`
}

func (o options) logs() error {
	live := o.action == "events"
	if o.request != "" && !runtime.ValidRequestID(o.request) {
		return errors.New("invalid request ID")
	}
	if live && (len(o.args) != 0 || o.process != "" && o.request != "") || len(o.args) > 1 {
		return errors.New(usage)
	}
	ctx, cancel := interrupt()
	defer cancel()
	feeds := map[string]*eventFeed{}
	since := time.Now()
	enc := json.NewEncoder(os.Stdout)
	for {
		events, finished, err := o.collectEvents(feeds, since)
		if err != nil {
			return err
		}
		slices.SortStableFunc(events, func(a, b event) int { return a.At.Compare(b.At) })
		for _, e := range events {
			if o.json {
				err = enc.Encode(e)
			} else {
				name := e.Actor
				if e.Project != "" {
					name = e.Project + "/" + name
				}
				line := fmt.Sprint(e.At.Format(time.RFC3339Nano), " ", name, " ", e.ID, " ", e.Action)
				if live && e.RequestID != "" {
					line += " request=" + e.RequestID
				}
				if e.From != "" {
					line += " from=" + e.From + " parent=" + e.ParentID
				}
				if e.Permission != "" {
					line += " " + e.Permission + " " + e.Tool
					if e.Target != "" {
						line += " to=" + e.Target
					}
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
				if live && e.CostUSD != nil {
					line += " estimated_usd=" + cost(e.CostUSD)
				}
				if live && e.Failure != "" {
					line += " error=" + e.Failure + e.Cause.Text()
				}
				_, err = fmt.Println(line)
			}
			if err != nil {
				return err
			}
		}
		if finished || !live && !o.follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(300 * time.Millisecond):
		}
	}
}
