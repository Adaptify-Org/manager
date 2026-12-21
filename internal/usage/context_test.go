package usage

import (
	"testing"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/project"
	"manager/runtime"
)

// Visible bytes can dwarf provider totals or be much smaller. Older records
// do not acquire a made-up price, cache hit count, token total or framing.
// Verifies: F2.16.
func TestContextCoverage(t *testing.T) {
	price := 0.02
	hit := int64(0)
	reg := runtime.Registry{}
	for id, u := range map[string]*driver.Usage{
		"old":     nil,
		"bad":     {PromptBytes: 40, InvalidCounters: true, CostUSD: &price},
		"absent":  {RoleBytes: 120},
		"zero":    {PromptBytes: 6, Tokens: &driver.Tokens{CacheRead: &hit}},
		"partial": {PromptBytes: 5, HistoryBytes: 800, Tokens: &driver.Tokens{Input: 2, Output: 1}},
	} {
		reg.Processes = append(reg.Processes, runtime.Process{ID: id, Actor: "chat", RequestID: id, Status: "succeeded",
			Definition: agent.Actor{Agent: agent.Agentfile{Driver: "docker-agent"}}, Usage: u})
	}
	var report Report
	report.Include(project.Project{}, reg, time.Time{}, true, func(runtime.Process) bool { return true })
	report.Rank()
	s := report.Totals
	if s.Runs != 5 || s.TokenRuns != 2 || *s.Tokens != 3 || s.CacheReadRuns != 1 || *s.CacheRead != 0 ||
		s.Reasoning != nil || s.Invalid != 1 || s.NoRecord != 1 || s.CostRuns != 1 || *s.CostUSD != price {
		t.Fatal(s)
	}
	for _, r := range report.Runs {
		switch r.Process {
		case "old":
			if r.TokenStatus != "no_record" || r.Context != nil || r.ContextTotal != nil {
				t.Fatal(r)
			}
		case "bad":
			if r.TokenStatus != "invalid" || r.Tokens != nil {
				t.Fatal(r)
			}
		case "absent":
			if r.TokenStatus != "missing" || r.Tokens != nil {
				t.Fatal(r)
			}
		case "zero":
			if r.TokenStatus != "reported" || *r.Tokens != 0 || *r.NonCached != 0 {
				t.Fatal(r)
			}
		case "partial":
			if r.NonCached != nil || len(r.Context) != 5 || r.Context[0] != (Component{"history", ContextSize{800, 200}}) ||
				r.Context[1] != (Component{"prompt", ContextSize{5, 2}}) || r.ContextTotal == nil || *r.ContextTotal != (ContextSize{805, 202}) {
				t.Fatal(r)
			}
		}
	}
}

// A running task shows its partial counts. Totals, the average and the
// peak keep only finished runs until the provider's final counts arrive.
// Verifies: F2.17.
func TestPartialUsage(t *testing.T) {
	cost := 0.01
	reg := runtime.Registry{}
	for i, status := range []string{"succeeded", "running", "exited", "starting"} {
		n := int64(10 * (i + 1))
		reg.Processes = append(reg.Processes, runtime.Process{ID: status, Actor: "chat", RequestID: status, Status: status, Started: time.Now(),
			Definition: agent.Actor{Agent: agent.Agentfile{Driver: "docker-agent"}},
			Usage:      &driver.Usage{ModelCalls: 1, Tokens: &driver.Tokens{Input: n}, CostUSD: &cost, Partial: status != "succeeded"}})
	}
	// The exited run lost its owner before the final write. The starting
	// run's counters broke while it ran.
	reg.Processes[3].Usage.Tokens, reg.Processes[3].Usage.InvalidCounters = nil, true
	var report Report
	report.Include(project.Project{}, reg, time.Time{}, true, func(runtime.Process) bool { return true })
	s := report.Totals
	if s.Runs != 4 || s.Running != 2 || s.TokenRuns != 1 || *s.Tokens != 10 || *s.Average != 10 || *s.Peak != 10 ||
		s.PeakProcess != "succeeded" || s.CostRuns != 1 || *s.CostUSD != cost || s.Invalid != 0 {
		t.Fatal(s)
	}
	for _, r := range report.Runs {
		if r.Process == "running" && (r.TokenStatus != "partial" || *r.Tokens != 20 || r.ElapsedMS == nil) ||
			r.Process == "succeeded" && r.TokenStatus != "reported" ||
			r.Process == "exited" && (r.TokenStatus != "missing" || r.Tokens != nil || r.Usage.CostUSD != nil || !r.Usage.Partial) ||
			r.Process == "starting" && r.TokenStatus != "invalid" {
			t.Fatal(r)
		}
	}
}

// Each visible component contributes once, including all served results.
// Attempts and provider cache reads do not multiply the size estimate.
// Verifies: F2.16.
func TestContextTotal(t *testing.T) {
	frame, definitions, cache := 3, 5, int64(900)
	run := Run{Driver: "docker-agent", Usage: &driver.Usage{
		Attempts: 2, PromptBytes: 1, FramingBytes: &frame,
		MCP:    &driver.MCPUsage{DefinitionsBytes: &definitions, Results: 2, ResultBytes: 9},
		Tokens: &driver.Tokens{Input: 1000, Output: 40, CacheRead: &cache},
	}}
	run.account()
	if run.ContextTotal == nil || *run.ContextTotal != (ContextSize{18, 7}) ||
		*run.Tokens != 1040 || *run.NonCached != 100 {
		t.Fatal(run)
	}
}
