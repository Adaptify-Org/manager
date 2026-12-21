package cli

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"manager/internal/project"
	"manager/internal/services"
	stats "manager/internal/usage"
	"manager/runtime"
)

// Trace requires an unambiguous match across the selected registries.
// Satisfies: F2.9.
func (o options) trace() error {
	if len(o.args) != 1 || o.args[0] == "" {
		return errors.New("use manager trace REQUEST_OR_PROCESS_ID [--json]")
	}
	var trace *stats.Trace
	var problem error
	err := o.snapshots(func(p project.Project, r runtime.Registry) {
		if !o.json {
			p.Name = p.Display()
		}
		found, err := stats.FindTrace(p, r, o.args[0])
		if err != nil {
			problem = err
		}
		if found != nil {
			if trace != nil {
				problem = errors.New("ID matches multiple projects, select one with -p NAME or -f FILE")
			}
			trace = found
		}
	})
	if err != nil || problem != nil {
		return errors.Join(err, problem)
	}
	if trace == nil {
		return errors.New("no recorded request or Process matches that ID")
	}
	if o.json {
		return output(trace)
	}
	fmt.Printf("PROJECT  %s  %s\n", trace.Root.Project, trace.Root.ProjectID)
	if trace.Incomplete {
		fmt.Println("Incomplete trace. A parent link is missing or inconsistent.")
	}
	printNode(trace.Root, "", "")
	fmt.Println("\n~ uses 4 bytes per token for scale. Provider-added context and replay may be invisible.")
	fmt.Println("Only reported tokens count toward totals. Cache reads are in input and reasoning is in output.")
	s := trace.Totals
	unit := "runs"
	if s.Runs == 1 {
		unit = "run"
	}
	_, err = fmt.Fprintf(os.Stdout, "\n%d %s, %d delegated, %s tokens (%d/%d measured), estimated USD %s (%d/%d reported)\n",
		s.Runs, unit, s.Delegated, number(s.Tokens), s.TokenRuns, s.Runs, cost(s.CostUSD), s.CostRuns, s.Runs)
	return err
}

// gateWord says in one word how a review's gate ended. Its output stays
// in its file: the operator's terminal never shows what agent code wrote.
func gateWord(g *services.Gate) string {
	switch {
	case g.Waited:
		return "waited"
	case !g.Ran && g.TimedOut:
		return "not_started_timed_out"
	case !g.Ran:
		return "not_started"
	case g.TimedOut:
		return "timed_out"
	case g.Exit != nil:
		return "exit:" + strconv.Itoa(*g.Exit)
	}
	return "no_exit_status"
}

func printNode(n *stats.Node, indent, branch string) {
	fmt.Printf("%s%s%s  %s  %s tokens  %s  %s\n", indent, branch, n.Actor, n.Status, number(n.Tokens), n.RequestID, n.Process)
	if branch == "├── " {
		indent += "│   "
	} else if branch != "" {
		indent += "    "
	}
	fmt.Printf("%s    %s identity=%s role=%s", indent, n.Driver, n.Identity, n.Role)
	if n.Thread != "" {
		fmt.Print(" thread=", n.Thread)
	}
	if n.Model != "" {
		fmt.Print(" model=", n.Model)
	}
	if n.Account != "" {
		fmt.Print(" account=", n.Account)
	}
	if n.Connection != "" {
		fmt.Print(" connection=", n.Connection)
	}
	if n.Checks != "" {
		fmt.Print(" checks=", n.Checks)
	}
	if g := n.Gate; g != nil {
		fmt.Print(" gate=", gateWord(g))
	}
	if n.GateOutput != "" {
		fmt.Print(" gate_output=", n.GateOutput)
	}
	if n.Copy != nil {
		fmt.Print(" copy=", n.Copy.Kept)
	}
	if n.DurationMS != nil {
		fmt.Print(" duration=", *n.DurationMS, "ms")
	}
	if n.Failure != "" {
		fmt.Print(" error=", n.Failure, n.Cause.Text())
	}
	if n.Engine != "" {
		fmt.Print(" engine_output=", n.Engine)
	}
	fmt.Println()
	printAccounting(os.Stdout, n.Run, indent+"    ", true)
	for i, child := range n.Children {
		prefix := "├── "
		if i == len(n.Children)-1 {
			prefix = "└── "
		}
		printNode(child, indent, prefix)
	}
}
