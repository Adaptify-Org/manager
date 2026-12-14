package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"
)

// Count model Actors twice, once by attachment and once by activity.
// A warm, idle Agent is online and has no active task.
// Satisfies: F2.7, S2.7.1, S1.3.2.
func printActorTotals(w *tabwriter.Writer, rows []actorStatus) {
	states := make(map[string]int)
	others := make(map[string]int)
	models, working := 0, 0
	for _, row := range rows {
		if row.State == "" {
			others[row.Status]++
			continue
		}
		models++
		states[row.State]++
		if row.Activity == "working" {
			working++
		}
	}
	fmt.Fprintf(w, "%d registered", len(rows))
	if models > 0 {
		fmt.Fprintf(w, "\nModel Actors  %d online, %d ready, %d blocked", states["online"], states["ready"], states["blocked"])
		if n := states["starting"]; n > 0 {
			fmt.Fprintf(w, ", %d starting", n)
		}
		fmt.Fprintf(w, "  %d working, %d idle", working, models-working)
	}
	if models == 0 || models < len(rows) {
		if models > 0 {
			fmt.Fprint(w, "\nOther Actors  ")
		} else {
			fmt.Fprint(w, ", ")
		}
		fmt.Fprintf(w, "%d running, %d idle", others["running"], others["idle"])
		if n := others["starting"]; n > 0 {
			fmt.Fprintf(w, ", %d starting", n)
		}
	}
	fmt.Fprintln(w)
}

// Label live Process IDs for humans. Quiet and JSON output keep raw IDs.
// Satisfies: F2.7.
func (row actorStatus) processLabels() string {
	if len(row.Processes) == 0 {
		return "-"
	}
	if row.State == "" {
		return strings.Join(row.Processes, ",")
	}
	labels := make([]string, 0, len(row.Processes))
	for _, id := range row.Processes {
		kind := "task"
		if id == row.AgentProcess {
			kind = "agent"
		}
		labels = append(labels, kind+"="+id)
	}
	return strings.Join(labels, ",")
}
