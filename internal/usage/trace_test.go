package usage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/project"
	"manager/internal/services"
	"manager/runtime"
)

// Delegation stays with its original request and project, including
// filtered views where the caller ran outside the selected time window.
// Verifies: F2.9, F2.10.
func TestLineage(t *testing.T) {
	p := project.Project{Name: "example", ID: "first"}
	task := func(id, actor, caller, parent string, tokens int64) runtime.Process {
		return runtime.Process{ID: id, Actor: actor, RequestID: "req-" + id, From: caller, ParentID: parent,
			Status: "succeeded", Brief: "secret", Connection: "work",
			Definition: agent.Actor{Identity: "staff", Role: "research", Agent: agent.Agentfile{Driver: "docker-agent"}},
			Usage:      &driver.Usage{Tokens: &driver.Tokens{Input: tokens, Output: 1}, Tools: map[string]int{"manager.list": 1}}}
	}
	reg := runtime.Registry{Processes: []runtime.Process{
		task("one", "chat", "", "", 10),
		task("two", "review", "chat", "one", 20),
		task("three", "review", "chat", "one", 30),
		task("four", "chat", "", "", 1),
	}}
	for _, id := range []string{"one", "req-one", "two", "req-three"} {
		trace, err := FindTrace(p, reg, id)
		if err != nil || trace == nil || trace.Incomplete || trace.Root.Process != "one" || len(trace.Root.Children) != 2 ||
			trace.Totals.Runs != 3 || trace.Totals.Delegated != 2 || *trace.Totals.Tokens != 63 || trace.Totals.Calls != 3 {
			t.Fatal(id, trace, err)
		}
		raw, _ := json.Marshal(trace)
		if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "four") {
			t.Fatal("unrelated or private metadata in trace")
		}
	}
	for by, expected := range map[string]string{"workflow": "chat", "request": "req-one", "model": "docker-agent/(default)", "identity": "staff", "role": "research", "connection": "work"} {
		report := Report{By: by}
		report.Include(p, reg, time.Time{}, false, func(proc runtime.Process) bool { return proc.From != "" })
		if len(report.Actors) != 1 || report.Actors[0].Group != expected || *report.Actors[0].Tokens != 52 || report.Totals.Delegated != 2 {
			t.Fatal(by, report)
		}
	}
	reg.Processes[1].ParentID = "missing"
	trace, err := FindTrace(p, reg, "two")
	if err != nil || trace == nil || !trace.Incomplete || trace.Totals.Runs != 1 {
		t.Fatal(trace, err)
	}
	reg.Processes[1].ParentID = "one"
	reg.Processes[0].From, reg.Processes[0].ParentID = "review", "two"
	if _, err := FindTrace(p, reg, "one"); err == nil {
		t.Fatal("accepted a cycle")
	}
}

// Two projects that both name their login main keep separate account rows,
// one for each account and model.
// Verifies: F2.8.
func TestAccountGroups(t *testing.T) {
	var report Report
	report.By = "account"
	for _, id := range []string{"first", "second"} {
		reg := runtime.Registry{Processes: []runtime.Process{{ID: "p-" + id, Actor: "chat", RequestID: "r", Status: "succeeded",
			Account: "main", Model: "openai/gpt-5", Definition: agent.Actor{Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5"}}}}}
		report.Include(project.Project{Name: id, ID: id}, reg, time.Time{}, false, func(runtime.Process) bool { return true })
	}
	if len(report.Actors) != 2 || report.Actors[0].ProjectID == report.Actors[1].ProjectID ||
		report.Actors[0].Group != "main/openai/gpt-5" || report.Actors[1].Group != "main/openai/gpt-5" {
		t.Fatal(report.Actors)
	}
}

// A trace names the copy that a run's first shell command kept behind its
// branch, as the task's result does, and says nothing of a run without one.
// Verifies: S1.21.4.
func TestTraceCopy(t *testing.T) {
	p := project.Project{Name: "example", ID: "first"}
	kept := &services.Copy{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40), Kept: "local_changes"}
	reg := runtime.Registry{Processes: []runtime.Process{
		{ID: "one", Actor: "dev", RequestID: "req-one", Status: "succeeded", Copy: kept},
		{ID: "two", Actor: "dev", RequestID: "req-two", Status: "succeeded"},
	}}
	trace, err := FindTrace(p, reg, "one")
	raw, _ := json.Marshal(trace)
	if err != nil || trace.Root.Copy == nil || *trace.Root.Copy != *kept ||
		!strings.Contains(string(raw), `"copy":{"base":"`+kept.Base+`","head":"`+kept.Head+`","kept":"local_changes"}`) {
		t.Fatal(string(raw), err)
	}
	trace, err = FindTrace(p, reg, "two")
	raw, _ = json.Marshal(trace)
	if err != nil || trace.Root.Copy != nil || strings.Contains(string(raw), `"copy"`) {
		t.Fatal(string(raw), err)
	}
}
