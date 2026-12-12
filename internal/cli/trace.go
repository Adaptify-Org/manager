package cli

import (
	"errors"
	"fmt"
	"os"

	"manager/internal/project"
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
	s := trace.Totals
	_, err = fmt.Fprintf(os.Stdout, "\n%d runs, %d delegated, %s tokens (%d/%d measured), estimated USD %s (%d/%d reported)\n",
		s.Runs, s.Delegated, number(s.Tokens), s.TokenRuns, s.Runs, cost(s.CostUSD), s.CostRuns, s.Runs)
	return err
}

func printNode(n *stats.Node, indent, branch string) {
	fmt.Printf("%s%s%s  %s  %s tokens  %s  %s\n", indent, branch, n.Actor, n.Status, number(n.Tokens), n.RequestID, n.Process)
	if branch == "├── " {
		indent += "│   "
	} else if branch != "" {
		indent += "    "
	}
	fmt.Printf("%s    %s", indent, n.Driver)
	if n.Model != "" {
		fmt.Print(" model=", n.Model)
	}
	if n.Connection != "" {
		fmt.Print(" connection=", n.Connection)
	}
	if n.Failure != "" {
		fmt.Print(" error=", n.Failure)
	}
	fmt.Println()
	if u := n.Usage; u != nil {
		if t := u.Tokens; t != nil {
			fmt.Printf("%s    input=%d cached=%s output=%d reasoning=%s estimated_usd=%s\n", indent,
				t.Input, number(t.CacheRead), t.Output, number(t.Reasoning), cost(u.CostUSD))
		}
		if n.Driver != "mcp" {
			fmt.Printf("%s    bytes  prompt=%d system=%d schema=%d role=%d history=%d\n", indent,
				u.PromptBytes, u.SystemBytes, u.SchemaBytes, u.RoleBytes, u.HistoryBytes)
		}
		if len(u.Tools) > 0 {
			fmt.Printf("%s    %s\n", indent, tools(u.Tools))
		}
	}
	for i, child := range n.Children {
		prefix := "├── "
		if i == len(n.Children)-1 {
			prefix = "└── "
		}
		printNode(child, indent, prefix)
	}
}
