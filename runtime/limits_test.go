package runtime

import (
	"testing"
	"time"

	"manager/agent"
	"manager/internal/driver"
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
