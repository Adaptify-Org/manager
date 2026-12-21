package runtime

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/testenv"
)

// Failed calls and delegated calls count against the applicable budgets.
// Midnight UTC starts a new accounting day without mutating history.
// Verifies: F1.14.
func TestDailyLimits(t *testing.T) {
	now := time.Date(2026, 12, 12, 23, 58, 0, 0, time.UTC)
	price, cap, tokens := 0.125, 0.25, int64(50)
	a := agent.Actor{Agent: agent.Agentfile{Driver: "docker-agent"}, Limits: &agent.Limits{Tokens: &tokens}}
	reg := Registry{Team: agent.NewTeam()}
	reg.Limits = &agent.Limits{Cost: &cap}
	reg.Actors["one"] = a
	reg.Actors["two"] = agent.Actor{Agent: a.Agent}
	proc := Process{Actor: "one", Definition: a, Started: now, Status: "failed", RequestID: "req1", From: "two",
		Usage: &driver.Usage{CostUSD: &price, Tokens: &driver.Tokens{Input: 45, Output: 5}}}
	reg.Processes = []Process{proc}
	if reg.limit("one", now) != "token_limit" || reg.limit("two", now) != "" {
		t.Fatal("wrong actor scope")
	}
	proc.Actor, proc.RequestID = "two", "req2"
	reg.Processes = append(reg.Processes, proc)
	if reg.limit("two", now) != "cost_limit" || reg.limit("one", now.Add(2*time.Minute)) != "" {
		t.Fatal("wrong daily budget")
	}
	reg.Processes[0].Usage = nil
	if reg.limit("one", now) != "cost_unavailable" {
		t.Fatal("unmeasured spend treated as free")
	}
}

// A reply whose Process records ended_by_sender, that its sender's end
// stopped it or kept Manager from writing its end, counts the usage
// measured until then, so a missing final count never refuses
// its Actor for the rest of the day. The same gap on a reply without that
// record, one a manager stop ended or recovery found exited after a
// crash, and on any task of the Actor's own still does.
// Verifies: F1.14, F1.11.
func TestCutReplyUsage(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tokens, price := int64(50), 0.125
	a := agent.Actor{Agent: agent.Agentfile{Driver: "docker-agent"}, Limits: &agent.Limits{Tokens: &tokens}}
	reg := Registry{Team: agent.NewTeam()}
	reg.Actors["coder"] = a
	partial := &driver.Usage{Partial: true, CostUSD: &price, Tokens: &driver.Tokens{Input: 10, Output: 2}}
	for _, status := range []string{"stopped", "exited"} {
		reg.Processes = []Process{{Actor: "coder", Definition: a, Started: now, Status: status, RequestID: "message-1", From: "lead", Thread: "one", Usage: partial, EndedBySender: true},
			{Actor: "coder", Definition: a, Started: now, Status: status, RequestID: "message-2", From: "lead", EndedBySender: true}}
		if got := reg.limit("coder", now); got != "" {
			t.Fatal("a cut reply refused its Actor:", status, got)
		}
		reg.Processes[0].Usage = &driver.Usage{Partial: true, Tokens: &driver.Tokens{Input: 45, Output: 5}}
		if got := reg.limit("coder", now); got != "token_limit" {
			t.Fatal("a cut reply's measured usage did not count:", status, got)
		}
		reg.Processes[0].Usage, reg.Processes[0].EndedBySender = partial, false
		if got := reg.limit("coder", now); got != "tokens_unavailable" {
			t.Fatal("a reply its sender's end did not stop counted as measured:", status, got)
		}
		reg.Processes[0].EndedBySender, reg.Processes[0].From = true, ""
		if got := reg.limit("coder", now); got != "tokens_unavailable" {
			t.Fatal("a cut task of the Actor's own counted as measured:", status, got)
		}
	}
}

// An owner killed mid-task leaves only the running reading on a Process
// that recovery marks exited. That reading is a gap in the daily budget,
// never a measurement that could admit more work.
// Verifies: F1.14, F2.17.
func TestKilledOwnerUsage(t *testing.T) {
	home, err := os.MkdirTemp(testenv.Temp(), "ar-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	h, err := Open(home, filepath.Join(home, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := agent.Load("../examples/team/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const name = "alice-dev"
	tokens, cap, price := int64(50), 0.25, 0.125
	a := c.Actors[name]
	a.Agent.Driver = "docker-agent"
	p := Process{ID: rand.Text(), Actor: name, Definition: a, Started: time.Now(), Status: "running", RequestID: "req1",
		Usage: &driver.Usage{PromptBytes: 5}, Revision: 1}
	if err := h.save(&Registry{Team: c.Team, Revision: 1, Processes: []Process{p}}); err != nil {
		t.Fatal(err)
	}
	owner, err := h.lease(p.leaseName())
	if err != nil || owner == nil {
		t.Fatalf("lease: %v", err)
	}
	m, stop := h.meter(name, p.ID)
	m.Usage(driver.Usage{ModelCalls: 1, Tokens: &driver.Tokens{Input: 10, Output: 2}, CostUSD: &price})
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		r, err := h.Snapshot()
		if err == nil && r.Processes[0].Usage.Partial {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("no running reading", r, err)
		}
	}
	stop()
	owner.Close()
	r, err := h.Snapshot()
	if err != nil || r.Processes[0].Status != "exited" || !r.Processes[0].Usage.Partial {
		t.Fatalf("lost exit: %+v %v", r, err)
	}
	r.Actors[name] = agent.Actor{Agent: a.Agent, Limits: &agent.Limits{Tokens: &tokens}}
	if got := r.limit(name, time.Now()); got != "tokens_unavailable" {
		t.Fatal("partial tokens counted as spent:", got)
	}
	r.Limits, r.Actors[name] = &agent.Limits{Cost: &cap}, agent.Actor{Agent: a.Agent}
	if got := r.limit(name, time.Now()); got != "cost_unavailable" {
		t.Fatal("partial cost counted as spent:", got)
	}
}
