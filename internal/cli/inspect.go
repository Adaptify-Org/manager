package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/project"
	"manager/runtime"
)

// Explicit selectors stay local. For a bare name, prefer the current
// registration, then look for one unambiguous visible match in this home.
// Satisfies: F2.15.
func (o options) inspectTarget() (project.Project, runtime.Registry, string, error) {
	var p project.Project
	var r runtime.Registry
	var err error
	if len(o.args) != 1 {
		return p, r, "", errors.New("use manager inspect [PROJECT/]ACTOR [--check] [--json]")
	}
	name := o.args[0]
	label, actor, qualified := strings.Cut(name, "/")
	if qualified {
		if !o.global || label == "" || actor == "" || strings.Contains(actor, "/") {
			return p, r, "", errors.New("use a project selector or PROJECT/ACTOR")
		}
		p, err = selectProject(label)
		name = actor
	} else {
		p, err = o.project()
	}
	if err != nil {
		return p, r, name, err
	}
	r, err = runtime.Read(p.Dir)
	if _, ok := r.Actors[name]; err != nil || ok {
		return p, r, name, err
	}
	if o.global && !qualified {
		var matches []string
		var issue error
		err = o.snapshots(func(candidate project.Project, reg runtime.Registry) {
			if _, ok := reg.Actors[name]; !ok {
				return
			}
			sessions, err := openSessions(candidate.Dir)
			archived, problem := archiveState(candidate, reg, sessions)
			issue = errors.Join(issue, err, problem)
			if !archived {
				p, r = candidate, reg
				matches = append(matches, candidate.Display()+"@"+candidate.ID+"/"+name)
			}
		})
		if err != nil || issue != nil {
			return p, r, name, errors.Join(err, issue)
		}
		if len(matches) == 1 {
			return p, r, name, nil
		}
		if len(matches) > 1 {
			return p, r, name, fmt.Errorf("ambiguous agent %q, use manager inspect with one of %s", name, strings.Join(matches, ", "))
		}
	}
	return p, r, name, fmt.Errorf("unknown actor %q", name)
}

func (o options) inspect() error {
	p, r, name, err := o.inspectTarget()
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
	a := r.Actors[name]
	hideAccountBindings(r)
	access := r.AccessFor(name)
	brief := r.Roles[a.Role].Brief
	active := []runtime.Process{}
	var last, lastRun *runtime.Process
	for i := range r.Processes {
		proc := &r.Processes[i]
		if proc.Actor == name {
			last = proc
			if !proc.Resident() {
				lastRun = proc
			}
			if proc.Status == "running" || proc.Status == "starting" {
				active = append(active, *proc)
			}
		}
	}
	view := viewOptions{filters: map[string][]string{"actor": {name}}}
	row := view.rows(p, r, sessions, archived)[0]
	workspace := ""
	if slices.Contains(access.MCP["manager"], "shell") {
		config, ok := driver.Shell(p.Dir, name, "", "", a)
		switch {
		case !ok:
			workspace = "unavailable"
		case config.Host:
			workspace = "host"
		case config.Persist:
			workspace = "persistent"
		default:
			workspace = "temporary"
		}
	}
	accounts := driver.Accounts(p.Dir, name, a)
	var accountChecks map[string]runtime.Readiness
	if o.check {
		ctx, cancel := interrupt()
		defer cancel()
		// The Actor's check is the account that serves its own model. Each
		// other account is checked on its own login: a key in its env file,
		// a ChatGPT sign-in or a Claude CLI login.
		check := r.CheckTask(ctx, p.Dir, name)
		accountChecks = make(map[string]runtime.Readiness)
		for _, account := range accounts {
			accountChecks[account.Name] = check
			if !account.Default {
				accountChecks[account.Name] = r.CheckAccount(ctx, p.Dir, name, account.Name)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		row.Readiness = &check
		if row.State == "ready" && check.State == "blocked" {
			row.State = "blocked"
		}
	}
	if o.json {
		inbox := slices.Contains(access.MCP["manager"], "inbox") && driver.InboxBinding(p.Dir, name, a) != ""
		report := map[string]any{
			"project": p.Name, "project_id": p.ID, "display_name": p.Display(), "name": name,
			"actor": a, "brief": brief, "access": access, "project_limits": r.Limits,
			"revision": r.Revision, "process": r.Live(name), "processes": active, "activity": row,
			"supports_workspace_id": true,
			"supports_process_api":  a.Agent.ModelTask(),
			"supports_inbox":        inbox,
			"supports_board":        inbox && slices.Contains(access.MCP["manager"], "board"),
		}
		if a.Agent.ModelTask() {
			report["workflow"] = a.Agent.EffectiveWorkflow()
		}
		if driver.ClaudeCLI(p.Dir, name, a) {
			report["model_engine"] = "claude-cli"
		}
		if len(accounts) > 0 {
			type accountView struct {
				driver.Account
				Readiness *runtime.Readiness `json:"readiness,omitempty"`
			}
			var views []accountView
			for _, account := range accounts {
				view := accountView{Account: account}
				if check, ok := accountChecks[account.Name]; ok {
					view.Readiness = &check
				}
				views = append(views, view)
			}
			report["accounts"] = views
		}
		if a.Instances {
			capacity := a.Capacity()
			if r.Limits != nil && r.Limits.Concurrency != nil {
				capacity = min(capacity, *r.Limits.Concurrency)
			}
			report["supports_instances"] = true
			report["instance_capacity"] = capacity
		}
		if workspace == "host" {
			// The grant is shown plainly: commands run as the operator.
			report["host_shell"] = true
		}
		if workspace != "" {
			report["shell_workspace"] = workspace
			if grants := driver.Terminals(p.Dir, name, a, access); len(grants) > 0 {
				report["terminals"] = grants
			}
			if names := driver.DevelopmentProjects(p.Dir, name, a); len(names) != 0 && workspace == "persistent" {
				report["development_projects"] = names
				report["supports_read_folders"] = true
				// Only whether each project's grant names a gate, never
				// the gate's command.
				report["development_gates"] = driver.DevelopmentGates(p.Dir, name, a)
				if a.Instances {
					report["supports_review_handoff"] = true
					report["supports_checked_candidate"] = true
					report["supports_candidate_handover"] = true
					if a.Agent.ModelTask() {
						report["supports_session_capture"] = true
					}
				}
			}
		}
		if last != nil {
			report["last_process_id"], report["last_connection"] = last.ID, last.Connection
		}
		if row.Readiness != nil {
			report["readiness"] = row.Readiness
		}
		return output(report)
	}
	return printInspection(p, r, row, access, lastRun, workspace, accountChecks)
}

func checkText(check runtime.Readiness) string {
	switch check.Reason {
	case "":
		return check.State
	case "actor_busy":
		return "busy"
	case "client_required":
		return "needs client"
	case "check_interrupted":
		return "check timed out"
	default:
		return strings.ReplaceAll(check.Reason, "_", " ")
	}
}

func printInspection(p project.Project, r runtime.Registry, row actorStatus, access agent.Access, last *runtime.Process, workspace string, checks map[string]runtime.Readiness) error {
	a := r.Actors[row.Actor]
	title := p.Display() + "/" + row.Actor
	if row.Archived {
		title += "  [archived]"
	}
	fmt.Println(title)
	// The registered brief is operator-provided text, never terminal control.
	brief := strings.Join(strings.Fields(r.Roles[a.Role].Brief), " ")
	fmt.Println(strings.Map(func(c rune) rune {
		if unicode.IsPrint(c) {
			return c
		}
		return -1
	}, brief))
	fmt.Println()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	field := func(label string, value any) { fmt.Fprintf(w, "%s\t%v\n", label, value) }
	if p.Name != p.Display() {
		field("Project key", p.Name)
	}
	field("Identity", a.Identity)
	field("Role", a.Role)
	driverLabel := a.Agent.Driver
	if a.Agent.Model != "" {
		driverLabel += " / " + a.Agent.Model
	}
	field("Driver", driverLabel)
	if a.Agent.ModelTask() {
		field("Workflow", a.Agent.EffectiveWorkflow())
	}
	if driver.ClaudeCLI(p.Dir, row.Actor, a) {
		field("Engine", "Claude CLI, one process per task")
	} else if a.Agent.ModelTask() && driver.StayOnline(p.Dir, row.Actor, a) != nil {
		field("Engine", "each account's own engine, one process per task")
	}
	terminals := driver.Terminals(p.Dir, row.Actor, a, access)
	for _, name := range slices.Sorted(maps.Keys(terminals)) {
		grant := terminals[name]
		memory := grant.Memory
		if memory == "" {
			memory = "256m"
		}
		field("Terminal", fmt.Sprintf("%s (live=%t, network=%t, memory=%s)", name, grant.Live, grant.Network, memory))
	}
	// Each approved account in the operator's order, with its provider,
	// the one that serves the Actor's own model and, when checked, its state.
	if accounts := driver.Accounts(p.Dir, row.Actor, a); len(accounts) > 0 {
		var names []string
		for _, account := range accounts {
			about := account.Provider
			if account.Default {
				about += ", default"
			}
			if check, ok := checks[account.Name]; ok {
				about += ", " + checkText(check)
			}
			names = append(names, fmt.Sprintf("%s (%s)", account.Name, about))
		}
		field("Accounts", strings.Join(names, ", "))
	}
	// The projects whose gate runs a reviewed change's code as the
	// operator, never the gate's command.
	var gated []string
	for project, granted := range driver.DevelopmentGates(p.Dir, row.Actor, a) {
		if granted {
			gated = append(gated, project)
		}
	}
	if len(gated) > 0 {
		slices.Sort(gated)
		field("Gates", strings.Join(gated, ", ")+" (run reviewed code as you, unsandboxed)")
	}
	if len(a.Connection) > 0 {
		field("Profile", a.Connection)
	}
	if check := row.Readiness; check != nil {
		desc := checkText(*check)
		if check.Connection != "" {
			desc += " via " + check.Connection
		}
		if a.Agent.ModelTask() && check.State == "ready" {
			desc += " (quota unknown)"
		}
		field("Check", desc)
		if _, next := refusalParts(check.Reason, check.Cause); next != "" {
			field("Next", next)
		}
	}
	status := row.Status
	if row.State != "" {
		status = row.State + " / " + row.Activity
		strategy := row.Strategy
		if a.Timeout != "" {
			strategy += " (" + a.Timeout + ")"
		}
		field("Strategy", strategy)
	}
	field("Status", fmt.Sprintf("%s  (%d/%d slots in use)", status, row.Active, row.Capacity))
	if len(row.Sessions) > 0 {
		field("Sessions", strings.Join(row.Sessions, ", "))
	}
	for _, id := range row.Processes {
		switch {
		case id == row.AgentProcess:
			field("Agent process", id)
		case row.State != "":
			field("Task process", id)
		default:
			field("Process", id)
		}
	}
	if len(a.Connection) > 0 {
		if duration := r.Timeout(row.Actor); duration > 0 {
			field("Task timeout", duration)
		} else {
			field("Task timeout", "unlimited")
		}
	}
	if s := limitsText(r.Limits); s != "" {
		field("Project limits", s)
	}
	if s := limitsText(a.Limits); s != "" {
		field("Agent limits", s)
	}
	list := func(label string, values []string) {
		if len(values) == 0 {
			field(label, "none")
		} else {
			field(label, strings.Join(values, ", "))
		}
	}
	list("Networks", a.Networks)
	list("Volume targets", a.Agent.Volumes)
	list("Compose volumes", a.Volumes)
	list("Skills", slices.Sorted(maps.Keys(access.Skills)))
	var tools []string
	for service, names := range access.MCP {
		for _, name := range names {
			tools = append(tools, service+"."+name)
		}
	}
	slices.Sort(tools)
	list("MCP tools", tools)
	if workspace == "host" {
		field("Shell workspace", "host: your own computer, as you, in the folder you start manager session in, with no sandbox")
	} else if workspace != "" {
		field("Shell workspace", workspace)
	}
	field("Runs", row.Runs)
	if last != nil {
		desc := last.Started.Local().Format("2006-01-02 15:04 MST") + "  " + last.Status
		if last.Connection != "" {
			desc += " via " + last.Connection
		}
		if row.State != "" {
			field("Latest task", desc)
		} else {
			field("Latest start", desc)
		}
		if last.RequestID != "" && last.Usage != nil {
			field("Trace", "manager trace "+last.ID)
		}
	}
	return w.Flush()
}

func limitsText(l *agent.Limits) string {
	if l == nil {
		return ""
	}
	var parts []string
	if l.Tokens != nil {
		parts = append(parts, fmt.Sprintf("%d tokens/day", *l.Tokens))
	}
	if l.Cost != nil {
		parts = append(parts, fmt.Sprintf("%g USD/day", *l.Cost))
	}
	if l.Concurrency != nil {
		parts = append(parts, fmt.Sprintf("%d concurrent", *l.Concurrency))
	}
	return strings.Join(parts, ", ")
}
