package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"manager/internal/project"
	"manager/runtime"
)

// Status lists each visible Actor once. A host view also identifies
// its project. Status preserves the original task view for API clients.
// Model state and activity distinguish an idle Agent from a cold Actor.
// Satisfies: F2.5, F2.7, S1.3.2, S2.7.1.
type actorStatus struct {
	Standby      *runtime.Participation `json:"standby,omitempty"`
	BoardOnly    bool                   `json:"board_only,omitempty"`
	Listening    *runtime.Participation `json:"listening,omitempty"`
	LastWake     *runtime.Wake          `json:"last_board_turn,omitempty"`
	State        string                 `json:"state,omitempty"`
	Activity     string                 `json:"activity,omitempty"`
	Strategy     string                 `json:"strategy,omitempty"`
	AgentProcess string                 `json:"agent_process,omitempty"`
	LastTaskID   string                 `json:"last_task_id,omitempty"`
	Pending      []string               `json:"pending_permissions,omitempty"`

	Project     string             `json:"project,omitempty"`
	DisplayName string             `json:"display_name,omitempty"`
	Readiness   *runtime.Readiness `json:"readiness,omitempty"`
	ProjectID   string             `json:"project_id,omitempty"`
	Actor       string             `json:"actor"`
	Identity    string             `json:"identity"`
	Role        string             `json:"role"`
	Status      string             `json:"status"`
	Process     string             `json:"process,omitempty"`
	Processes   []string           `json:"processes,omitempty"`
	Driver      string             `json:"driver"`
	Capacity    int                `json:"capacity"`
	Active      int                `json:"active"`
	Sessions    []string           `json:"sessions,omitempty"`
	Kind        string             `json:"project_kind"`
	Archived    bool               `json:"archived,omitempty"`
	Runs        int                `json:"runs"`
	LastRun     *time.Time         `json:"last_run,omitempty"`
	Result      string             `json:"last_status,omitempty"`
}

// Keep the partner's read-only summary and the Actors dashboard in sync.
func (row actorStatus) dashboardState() string {
	if len(row.Pending) > 0 {
		return "permission"
	}
	if row.Active > 0 {
		return "working"
	}
	if row.Activity == "listening" || row.Activity == "standby" {
		return row.Activity
	}
	if row.State != "" {
		return row.State
	}
	return row.Status
}

type viewOptions struct {
	global, quiet, all bool
	filters            map[string][]string
}

func (o *options) addFilter(expr string) error {
	key, value, _ := strings.Cut(expr, "=")
	if value == "" {
		return errors.New("expected field=value")
	}
	switch key {
	case "project", "project_id", "actor", "identity", "role", "process", "driver":
	case "model", "connection", "from", "parent_id", "request_id", "session":
		if o.action != "stats" {
			return fmt.Errorf("%s is a stats filter", key)
		}
	case "status":
		allowed := []string{"running", "starting", "idle", "online", "ready", "blocked", "working"}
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

func (o viewOptions) matchesStatus(row actorStatus) bool {
	return o.match("status", row.Status) || o.match("status", row.State) || o.match("status", row.Activity)
}

func (o viewOptions) matchesActor(row actorStatus) bool {
	return (o.match("project", row.Project) || o.match("project", row.DisplayName)) && o.match("project_id", row.ProjectID) && o.match("actor", row.Actor) &&
		o.match("role", row.Role) && o.match("identity", row.Identity)
}

func (o viewOptions) matches(row actorStatus) bool {
	return o.matchesActor(row) && o.matchesStatus(row) && o.match("process", row.Process)
}

func (o viewOptions) rows(p project.Project, r runtime.Registry, sessions map[string][]string, archived bool) []actorStatus {
	active := make(map[string][]runtime.Process)
	resident := make(map[string]runtime.Process)
	runs := make(map[string]int)
	last := make(map[string]runtime.Process)
	for _, proc := range r.Processes {
		if proc.Resident() {
			if proc.Status == "running" || proc.Status == "starting" {
				resident[proc.Actor] = proc
			}
			continue
		}
		runs[proc.Actor]++
		last[proc.Actor] = proc
		if proc.Status == "running" || proc.Status == "starting" {
			active[proc.Actor] = append(active[proc.Actor], proc)
		}
	}
	rows := make([]actorStatus, 0, len(r.Actors))
	for _, name := range slices.Sorted(maps.Keys(r.Actors)) {
		a := r.Actors[name]
		row := actorStatus{Project: p.Name, DisplayName: p.Display(), ProjectID: p.ID, Actor: name, Identity: a.Identity, Role: a.Role, Status: "idle"}
		if !o.matchesActor(row) || !o.match("driver", a.Agent.Driver) {
			continue
		}
		row.Driver, row.Capacity, row.Sessions = a.Agent.Driver, a.Capacity(), sessions[name]
		row.Kind, row.Archived, row.Runs = p.Kind(), archived, runs[name]
		if proc, ok := last[name]; ok {
			row.LastRun, row.Result = &proc.Started, proc.Status
			if proc.Definition.Agent.ModelTask() {
				row.LastTaskID = proc.ID
			}
		}
		row.Active = len(active[name])
		if a.Agent.Driver == "harness" {
			row.State, row.Activity, row.Strategy = "offline", "-", "detachable"
			if !archived && row.Active == 0 {
				row.Standby = r.Waiting(p.Dir, name)
				if row.Standby != nil {
					row.Activity = "standby"
				}
			}
			if proc, ok := last[name]; ok && len(proc.Wakes) > 0 {
				row.LastWake = &proc.Wakes[len(proc.Wakes)-1]
			}
		}
		if a.Agent.Driver == "harness" && row.Active > 0 {
			proc := active[name][0]
			row.BoardOnly = proc.BoardOnly
			row.State, row.Activity = "online", "idle"
			if g := proc.Listening; g != nil && g.Remaining > 0 && time.Now().Before(g.Until) && r.Revision == proc.Revision {
				row.Listening = g
				row.Activity = "listening"
			}
			row.Active = 0
			if active[name][0].Working {
				row.Active, row.Activity = 1, "working"
			}
		}
		if a.Agent.ModelTask() {
			row.State, row.Activity = "ready", "idle"
			if a.Agent.Driver == "docker-agent" {
				row.Strategy = a.Lifetime()
			} else {
				row.Strategy = "one-shot"
			}
			if worker, ok := resident[name]; ok {
				row.AgentProcess, row.State = worker.ID, "online"
				if worker.Status == "starting" {
					row.State = "starting"
				}
				if o.match("process", worker.ID) {
					row.Process = worker.ID
					row.Processes = append(row.Processes, worker.ID)
				}
			} else if row.Active == 0 && !r.ReadyLocally(p.Dir, name) {
				row.State = "blocked"
			}
			if row.Active > 0 {
				row.Activity, row.State = "working", "online"
			}
		}
		// A Process filter narrows the IDs shown, never the Actor's activity.
		for _, proc := range active[name] {
			row.Status = proc.Status
			if o.match("process", proc.ID) {
				row.Process = proc.ID
				row.Processes = append(row.Processes, proc.ID)
				for _, q := range proc.Permissions {
					if q.State == "pending" {
						row.Pending = append(row.Pending, q.ID)
					}
				}
			}
		}
		if o.matchesStatus(row) && o.match("process", row.Process) {
			if !o.global {
				row.Project, row.ProjectID = "", "" // keep the project JSON envelope
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// Limit simultaneous engine probes and keep their output in project order.
// The selected rows are already filtered and no registry lock is held.
// Satisfies: F2.14.
func checkAgents(ctx context.Context, dir string, r runtime.Registry, rows []actorStatus) {
	var checks sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := range rows {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		checks.Go(func() {
			defer func() { <-slots }()
			result := r.CheckTask(ctx, dir, rows[i].Actor)
			rows[i].Readiness = &result
			if rows[i].State == "ready" && result.State == "blocked" {
				rows[i].State = "blocked"
			}
		})
	}
	checks.Wait()
}

func (o options) ps() error {
	ctx, cancel := interrupt()
	defer cancel()
	rows := []actorStatus{}
	var name, display string
	var revision uint64
	var statusErrors error
	hidden := 0
	problems := o.snapshots(func(p project.Project, r runtime.Registry) {
		name, display, revision = p.Name, p.Display(), r.Revision
		sessions, err := openSessions(p.Dir)
		archived, problem := archiveState(p, r, sessions)
		statusErrors = errors.Join(statusErrors, err, problem)
		if archived && err == nil && o.global && !o.all {
			hidden += len(r.Actors)
			return
		}
		view := o.viewOptions
		if o.check && slices.Contains(view.filters["status"], "blocked") {
			view.filters = maps.Clone(view.filters)
			view.filters["status"] = append(slices.Clone(view.filters["status"]), "ready")
		}
		selected := view.rows(p, r, sessions, archived)
		if o.check {
			checkAgents(ctx, p.Dir, r, selected)
			selected = slices.DeleteFunc(selected, func(row actorStatus) bool { return !o.matchesStatus(row) })
		}
		rows = append(rows, selected...)
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	problems = errors.Join(problems, statusErrors)
	if !o.global && problems != nil {
		return problems
	}
	// Keep healthy projects visible, but signal an incomplete inventory.
	if o.json {
		if !o.global {
			return output(map[string]any{"project": name, "display_name": display, "actors": rows, "revision": revision})
		}
		return errors.Join(problems, output(map[string]any{"actors": rows}))
	}
	return errors.Join(problems, o.printRows(display, rows, hidden))
}

func (o options) snapshots(visit func(project.Project, runtime.Registry)) error {
	return o.readProjects(visit, nil)
}

func (o options) readProjects(visit func(project.Project, runtime.Registry), unavailable func(project.Project, error)) error {
	read := runtime.Read
	if o.action == "ps" || o.action == "center" {
		read = runtime.ReadStatus
	}
	if !o.global {
		p, err := o.project()
		if err != nil {
			return err
		}
		r, err := read(p.Dir)
		if err == nil {
			visit(p, r)
		} else if unavailable != nil {
			unavailable(p, err)
			return nil
		}
		return err
	}

	home, err := managerHome()
	if err != nil {
		return err
	}
	projects, problems := project.Discover(home)
	for _, p := range projects {
		r, err := read(p.Dir)
		if err != nil {
			if unavailable != nil {
				unavailable(p, err)
				continue
			}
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

func (o options) printRows(name string, rows []actorStatus, hidden int) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if o.quiet {
		for _, row := range rows {
			for _, id := range row.Processes {
				fmt.Fprintln(w, id)
			}
		}
		return w.Flush()
	}
	names := projectNames{}
	ready := 0
	for _, row := range rows {
		names.add(row.DisplayName, row.ProjectID)
		if row.Readiness != nil && row.Readiness.State == "ready" {
			ready++
		}
	}
	for i := 0; i < len(rows); {
		first := rows[i]
		end := i + 1
		for end < len(rows) && rows[end].ProjectID == first.ProjectID {
			end++
		}
		if o.global {
			name = names.label(first.DisplayName, first.ProjectID)
		}
		fmt.Fprintf(w, "PROJECT  %s  (%s)", name, first.Kind)
		if o.details && first.Project != "" && first.Project != first.DisplayName {
			fmt.Fprintf(w, "  key=%s", first.Project)
		}
		if first.Archived {
			fmt.Fprint(w, "  [archived]")
		}
		fmt.Fprintln(w)
		o.printAgents(w, rows[i:end])
		printNext(w, rows[i:end])
		for _, row := range rows[i:end] {
			if g := row.Listening; g != nil {
				fmt.Fprintf(w, "  %s listens to %s · %d Board turns left until %s · shell %t\n", row.Actor, strings.Join(g.From, ","), g.Remaining, g.Until.Local().Format(time.RFC3339), g.Shell)
			}
			if turn := row.LastWake; turn != nil {
				fmt.Fprintf(w, "  %s · Board %s from %s · #%s · %s\n", row.Actor, turn.Kind, turn.From, turn.NeedID, turn.State)
			}
			for _, id := range row.Pending {
				fmt.Fprintln(w, "  Waiting for permission ", row.Actor, " ", id, "  See manager permissions")
			}
		}
		fmt.Fprintln(w)
		i = end
	}
	if len(rows) == 0 && !o.global {
		fmt.Fprintf(w, "PROJECT  %s\n", name)
	}
	printActorTotals(w, rows)
	if o.check && len(rows) > 0 {
		fmt.Fprintf(w, "%d of %d ready locally.", ready, len(rows))
		if slices.ContainsFunc(rows, func(row actorStatus) bool { return row.Strategy != "" }) {
			fmt.Fprint(w, " Provider quota is unknown.")
		}
		fmt.Fprintln(w)
	}
	if hidden > 0 && len(o.filters) == 0 {
		fmt.Fprintf(w, "%d archived agents hidden. Use manager ps -a to include them.\n", hidden)
	}
	return w.Flush()
}

func (o options) printAgents(w *tabwriter.Writer, rows []actorStatus) {
	parallel := slices.ContainsFunc(rows, func(row actorStatus) bool { return row.Capacity > 1 })
	sessions := slices.ContainsFunc(rows, func(row actorStatus) bool { return len(row.Sessions) > 0 })
	models := slices.ContainsFunc(rows, func(row actorStatus) bool { return row.Strategy != "" })
	live := slices.ContainsFunc(rows, func(row actorStatus) bool { return len(row.Processes) > 0 })
	fmt.Fprint(w, "  ACTOR\tDRIVER\tSTATE")
	if models {
		fmt.Fprint(w, "\tACTIVITY\tSTRATEGY")
	}
	if o.details {
		fmt.Fprint(w, "\tIDENTITY\tROLE")
	}
	if parallel {
		fmt.Fprint(w, "\tSLOTS")
	}
	if sessions {
		fmt.Fprint(w, "\tSESSIONS")
	}
	if o.check {
		fmt.Fprint(w, "\tCHECK\tPROFILE")
	}
	if !o.check || o.details {
		fmt.Fprint(w, "\tRUNS\tLAST START (LOCAL)\tRESULT")
	}
	if live {
		fmt.Fprint(w, "\tPROCESS")
	}
	fmt.Fprintln(w)
	for _, row := range rows {
		state := row.Status
		if row.State != "" {
			state = row.State
		}
		fmt.Fprintf(w, "  %s\t%s\t%s", row.Actor, row.Driver, state)
		if models {
			if row.Strategy == "" {
				fmt.Fprint(w, "\t-\t-")
			} else {
				fmt.Fprintf(w, "\t%s\t%s", row.Activity, row.Strategy)
			}
		}
		if o.details {
			fmt.Fprintf(w, "\t%s\t%s", row.Identity, row.Role)
		}
		if parallel {
			fmt.Fprintf(w, "\t%d/%d", row.Active, row.Capacity)
		}
		if sessions {
			fmt.Fprintf(w, "\t%d", len(row.Sessions))
		}
		if check := row.Readiness; check != nil {
			profile := check.Connection
			if profile == "" {
				profile = "-"
			}
			fmt.Fprintf(w, "\t%s\t%s", checkText(*check), profile)
		}
		if !o.check || o.details {
			when, result := "never", "-"
			if row.LastRun != nil {
				when, result = row.LastRun.Local().Format("2006-01-02 15:04"), row.Result
			}
			fmt.Fprintf(w, "\t%d\t%s\t%s", row.Runs, when, result)
		}
		if live {
			fmt.Fprint(w, "\t", row.processLabels())
		}
		fmt.Fprintln(w)
	}
}

// printNext writes, below a project's checked Actors, what to do about
// each refusal Manager knows a next step for, once, with the Actors it
// blocks.
// Satisfies: F1.10.
func printNext(w io.Writer, rows []actorStatus) {
	var nexts []string
	actors := map[string][]string{}
	for _, row := range rows {
		if row.Readiness == nil {
			continue
		}
		if _, next := refusalParts(row.Readiness.Reason, row.Readiness.Cause); next != "" {
			if actors[next] == nil {
				nexts = append(nexts, next)
			}
			actors[next] = append(actors[next], row.Actor)
		}
	}
	for _, next := range nexts {
		fmt.Fprintf(w, "  %s: %s\n", strings.Join(actors[next], ", "), next)
	}
}
