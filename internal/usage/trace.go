package usage

import (
	"errors"
	"os"

	"manager/internal/project"
	"manager/runtime"
)

// Trace follows recorded parent IDs within a single registry. A Process
// name or a timestamp is never enough to infer a missing parent.
// Satisfies: F2.9, F2.10.
type Trace struct {
	Root       *Node   `json:"root"`
	Totals     Summary `json:"totals"`
	Incomplete bool    `json:"incomplete"`
}

// Node describes only this Process. Its children have separate measurements.
type Node struct {
	Run
	Children []*Node `json:"children,omitempty"`
	// Engine names the private file that keeps the engine's own words
	// about a failed run. Only the operator's terminal shows it.
	Engine string `json:"-"`
	// GateOutput names the private file that keeps all a review's gate
	// wrote, up to its bound. Only the operator's terminal shows it.
	GateOutput string `json:"-"`
}

type lineage map[string]*runtime.Process

func index(r runtime.Registry) lineage {
	byID := make(lineage, len(r.Processes))
	for i := range r.Processes {
		p := &r.Processes[i]
		byID[p.ID] = p
	}
	return byID
}

func (l lineage) root(p *runtime.Process) (*runtime.Process, error) {
	for depth := 0; p.ParentID != ""; depth++ {
		parent := l[p.ParentID]
		if parent == nil || parent.Actor != p.From {
			break
		}
		if depth >= len(l) {
			return nil, errors.New("cyclic Process history")
		}
		p = parent
	}
	return p, nil
}

func (l lineage) group(p runtime.Process, by string) string {
	switch by {
	case "workflow", "request":
		root, err := l.root(&p)
		if err != nil || root.From != "" || root.ParentID != "" {
			return "(unlinked)"
		}
		if by == "workflow" {
			return root.Actor
		}
		if root.RequestID == "" {
			return root.ID
		}
		return root.RequestID
	case "connection":
		if p.Connection != "" {
			return p.Connection
		}
		return "(unknown)"
	case "account":
		// One row for each account and model it ran.
		if p.Account == "" {
			return "(unknown)"
		}
		return p.Account + "/" + p.ResolvedModel()
	case "session":
		if p.SessionID == "" {
			return "(no session)"
		}
		return p.SessionID
	case "model":
		if p.ResolvedModel() == "" {
			return p.Definition.Agent.Driver + "/(default)"
		}
		return p.Definition.Agent.Driver + "/" + p.ResolvedModel()
	case "identity":
		return p.Definition.Identity
	case "role":
		return p.Definition.Role
	default:
		return p.Actor
	}
}

// FindTrace accepts a request ID or Process ID, including one of the
// children. A nil result means this project has no match.
func FindTrace(project project.Project, r runtime.Registry, id string) (*Trace, error) {
	var match *runtime.Process
	for i := range r.Processes {
		p := &r.Processes[i]
		if id == "" || (p.RequestID != id && p.ID != id) {
			continue
		}
		if match != nil {
			return nil, errors.New("ambiguous request or Process ID")
		}
		match = p
	}
	if match == nil {
		return nil, nil
	}
	parents := index(r)
	if len(parents) != len(r.Processes) {
		return nil, errors.New("duplicate Process ID")
	}
	root, err := parents.root(match)
	if err != nil {
		return nil, err
	}
	children := make(map[string][]*runtime.Process)
	for i := range r.Processes {
		p := &r.Processes[i]
		if p.ParentID != "" {
			children[p.ParentID] = append(children[p.ParentID], p)
		}
	}
	trace := &Trace{Incomplete: root.From != "" || root.ParentID != ""}
	var walk func(*runtime.Process) *Node
	walk = func(p *runtime.Process) *Node {
		node := &Node{Run: describe(project, *p)}
		if path := runtime.EnginePath(project.Dir, p.ID); p.Status == "failed" && path != "" {
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				node.Engine = path
			}
		}
		if path := runtime.GatePath(project.Dir, p.ID); path != "" {
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				node.GateOutput = path
			}
		}
		trace.Totals.count(*p, node.Tokens)
		for _, child := range children[p.ID] {
			if child.From != p.Actor {
				trace.Incomplete = true
				continue
			}
			node.Children = append(node.Children, walk(child))
		}
		return node
	}
	trace.Root = walk(root)
	return trace, nil
}
