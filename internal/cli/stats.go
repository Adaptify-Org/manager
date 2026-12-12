package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"manager/internal/project"
	stats "manager/internal/usage"
	"manager/runtime"
)

// Stats is a snapshot of provider tasks, independent of where the command
// runs. Use a project selector to restrict the report to a single team.
// Satisfies: F2.8.
func (o options) stats() error {
	var since time.Time
	if o.today {
		since = time.Now().UTC().Truncate(24 * time.Hour)
	} else if o.since > 0 {
		since = time.Now().Add(-o.since)
	}
	var actor string
	if len(o.args) > 0 {
		actor = o.args[0]
	}
	report := stats.Report{By: o.by, Actors: []stats.Actor{}}
	problems := o.snapshots(func(p project.Project, r runtime.Registry) {
		key := p.Name
		if !o.json {
			p.Name = p.Display()
		}
		report.Include(p, r, since, o.details, func(proc runtime.Process) bool {
			a := proc.Definition
			row := actorStatus{Project: key, DisplayName: p.Display(), ProjectID: p.ID, Actor: proc.Actor, Identity: a.Identity, Role: a.Role, Status: proc.Status, Process: proc.ID}
			return (actor == "" || actor == proc.Actor) && o.matches(row) && o.match("driver", a.Agent.Driver) &&
				o.match("model", a.Agent.Model) && o.match("connection", proc.Connection) && o.match("from", proc.From) &&
				o.match("parent_id", proc.ParentID) && o.match("request_id", proc.RequestID) && o.match("session", proc.SessionID)
		})
	})
	if !o.global && problems != nil {
		return problems
	}
	report.Rank()
	if o.json {
		return errors.Join(problems, output(report))
	}
	return errors.Join(problems, printStats(report))
}

func number(n *int64) string {
	if n == nil {
		return "-"
	}
	return fmt.Sprint(*n)
}

func cost(usd *float64) string {
	if usd == nil {
		return "-"
	}
	return fmt.Sprintf("%.6g", *usd)
}

func tools(counts map[string]int) string {
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, fmt.Sprintf("%s=%d", name, counts[name]))
	}
	return strings.Join(parts, " ")
}

func printStats(r stats.Report) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if len(r.Actors) == 0 {
		fmt.Fprintln(w, "No agent tasks or MCP sessions in this selection.")
		return w.Flush()
	}
	names := projectNames{}
	for _, a := range r.Actors {
		names.add(a.Project, a.ProjectID)
	}
	column := strings.ToUpper(r.By)
	if column == "" {
		column = "ACTOR"
	}
	fmt.Fprintf(w, "PROJECT\t%s\tRUNS\tDELEGATED\tFAILED\tMEASURED\tTOKENS\tAVG\tMAX\tINPUT\tCACHED\tOUTPUT\tTOOLS\tEST USD\n", column)
	printRow := func(project, actor string, s stats.Summary) {
		calls := "-"
		if s.ToolRuns > 0 {
			calls = fmt.Sprint(s.Calls)
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d/%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			project, actor, s.Runs, s.Delegated, s.Failed, s.TokenRuns, s.Runs, number(s.Tokens), number(s.Average),
			number(s.Peak), number(s.Input), number(s.CacheRead), number(s.Output), calls, cost(s.CostUSD))
	}
	for _, a := range r.Actors {
		label := a.Actor
		if label == "" {
			label = a.Group
		}
		printRow(names.label(a.Project, a.ProjectID), label, a.Summary)
	}
	printRow("TOTAL", "", r.Totals)
	fmt.Fprintf(w, "\nReported values only. Cache reads are included in input. Cost reported for %d/%d runs.\n",
		r.Totals.CostRuns, r.Totals.Runs)
	if len(r.Totals.Tools) > 0 {
		fmt.Fprintln(w, "Tool calls", tools(r.Totals.Tools))
	}
	s := r.Totals
	if s.PromptBytes+s.HistoryBytes > 0 {
		fmt.Fprintf(w, "Recorded bytes  prompt=%d system=%d schema=%d role=%d history=%d  repeated session prompts=%d\n",
			s.PromptBytes, s.SystemBytes, s.SchemaBytes, s.RoleBytes, s.HistoryBytes, s.Repeated)
	}
	if s.PeakProcess != "" {
		fmt.Fprintln(w, "Largest run  manager trace", s.PeakProcess)
	}
	if len(r.Runs) == 0 {
		fmt.Fprintln(w, "Use manager stats ACTOR for individual runs, largest first.")
	}
	for _, run := range r.Runs {
		fmt.Fprintf(w, "\n%s  %s/%s  %s  %s tokens  %s\n", run.Started.Format(time.RFC3339),
			names.label(run.Project, run.ProjectID), run.Actor, run.Status, number(run.Tokens), run.Process)
		fmt.Fprintf(w, "  identity=%s role=%s revision=%d driver=%s", run.Identity, run.Role, run.Revision, run.Driver)
		if run.Model != "" {
			fmt.Fprint(w, " model=", run.Model)
		}
		if run.Connection != "" {
			fmt.Fprint(w, " connection=", run.Connection)
		}
		fmt.Fprint(w, "\n  request=", run.RequestID)
		if run.SessionID != "" {
			fmt.Fprint(w, " session=", run.SessionID)
		}
		if run.From != "" {
			fmt.Fprint(w, " from=", run.From, " parent=", run.ParentID)
		}
		if run.DurationMS != nil {
			fmt.Fprint(w, " duration=", *run.DurationMS, "ms")
		}
		if run.Failure != "" {
			fmt.Fprint(w, " error=", run.Failure)
		}
		fmt.Fprintln(w)
		if u := run.Usage; u != nil {
			if run.Driver == "mcp" {
				fmt.Fprintln(w, "  MCP calls", tools(u.Tools))
				continue
			}
			fmt.Fprintf(w, "  bytes  prompt=%d system=%d schema=%d role=%d history=%d\n", u.PromptBytes, u.SystemBytes, u.SchemaBytes, u.RoleBytes, u.HistoryBytes)
			if t := u.Tokens; t != nil {
				fmt.Fprintf(w, "  tokens input=%d cache_read=%s cache_write=%s output=%d reasoning=%s\n",
					t.Input, number(t.CacheRead), number(t.CacheWrite), t.Output, number(t.Reasoning))
			}
			fmt.Fprintf(w, "  estimated_usd=%s attempts=%d", cost(u.CostUSD), u.Attempts)
			if len(u.Tools) > 0 {
				fmt.Fprint(w, " ", tools(u.Tools))
			}
			fmt.Fprintln(w)
		}
	}
	return w.Flush()
}
