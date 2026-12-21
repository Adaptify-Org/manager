package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	stats "manager/internal/usage"
)

// Rebuild each frame from the registries. A task starting and finishing
// between polls still contributes once. Ctrl-C only stops this reader.
// Satisfies: F2.17.
func (o options) watchStats() error {
	ctx, cancel := interrupt()
	defer cancel()
	watch := time.Now().UTC()
	info, err := os.Stdout.Stat()
	redraw := err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
	enc := json.NewEncoder(os.Stdout)
	ticker := time.NewTicker(o.interval)
	defer ticker.Stop()
	for i := 1; ; i++ {
		report, err := o.collectStats(time.Now().UTC(), watch)
		if err != nil {
			return err
		}
		if o.json {
			err = enc.Encode(report)
		} else {
			if redraw && i > 1 {
				fmt.Print("\033[H\033[2J")
			}
			err = o.printLive(report)
		}
		if err != nil || i == o.count {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (o options) printLive(r stats.Report) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	window := "since midnight UTC"
	if r.Window != nil {
		window = "active and finished since " + r.Window.Format("15:04:05 UTC")
	} else if o.since > 0 {
		window = "started in the last " + o.since.String()
	}
	fmt.Fprintf(w, "LIVE  %s  %s  %d running\n", r.SampledAt.Format("15:04:05 UTC"), window, r.Totals.Running)
	if len(r.Actors) == 0 {
		fmt.Fprintln(w, "Waiting for agent tasks or MCP sessions in this selection.")
		return w.Flush()
	}
	names := projectNames{}
	for _, a := range r.Actors {
		names.add(a.Project, a.ProjectID)
	}
	if r.Totals.Running > 0 {
		fmt.Fprintln(w, "\nAGENT\tELAPSED\tREMAINING\tDRIVER\tCONNECTION\tTOKENS\tMODEL CALLS\tCONTEXT\tEST USD\tTOOLS\tREQUEST")
		for _, run := range r.Runs {
			if run.ElapsedMS == nil {
				continue
			}
			left, tokens, model, context, price, calls := "-", run.TokenStatus, "-", "-", "-", "-"
			if run.Deadline != nil {
				left = max(0, run.Deadline.Sub(*r.SampledAt)).Round(time.Second).String()
			}
			if run.Tokens != nil {
				tokens = number(run.Tokens) + " " + run.TokenStatus
			}
			if u := run.Usage; u != nil {
				if run.TokenStatus != "unavailable" && run.TokenStatus != "pending" {
					model = fmt.Sprint(u.ModelCalls)
				}
				if u.ContextTokens != nil || u.ContextLimit != nil {
					context = number(u.ContextTokens) + "/" + number(u.ContextLimit)
				}
				price = cost(u.CostUSD)
				if len(u.Tools) > 0 {
					calls = tools(u.Tools)
				}
			}
			fmt.Fprintf(w, "%s/%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", names.label(run.Project, run.ProjectID), run.Actor,
				time.Duration(*run.ElapsedMS)*time.Millisecond, left, run.Driver, run.Connection, tokens, model, context, price, calls, run.RequestID)
		}
		fmt.Fprintln(w, "Running counts are partial until the task ends.")
	}
	column := strings.ToUpper(o.by)
	if column == "" {
		column = "ACTOR"
	}
	fmt.Fprintf(w, "\nPROJECT\t%s\tRUNS\tACTIVE\tFAILED\tMEASURED\tTOKENS\tTOOLS\tEST USD\n", column)
	row := func(project, label string, s stats.Summary) {
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d/%d\t%s\t%s\t%s\n", project, label,
			s.Runs, s.Running, s.Failed, s.TokenRuns, s.Runs, number(s.Tokens), callCount(s), cost(s.CostUSD))
	}
	for _, a := range r.Actors {
		row(names.label(a.Project, a.ProjectID), a.Actor+a.Group, a.Summary)
	}
	row("TOTAL", "", r.Totals)
	fmt.Fprintf(w, "Provider totals arrive at completion. Cost reported for %d/%d runs.\n", r.Totals.CostRuns, r.Totals.Runs)
	if len(r.Totals.Tools) > 0 {
		fmt.Fprintln(w, "Tool calls", tools(r.Totals.Tools))
	}
	if r.Totals.PeakProcess != "" {
		fmt.Fprintln(w, "Largest run  manager trace", r.Totals.PeakProcess)
	}
	if o.details {
		printRuns(w, r.Runs, names)
	}
	return w.Flush()
}
