package runtime

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/services"
)

// The MCP server may still have the final call when a provider exits.
// A complete provider transcript of the same call must not double it.
// Verifies: F2.16, F2.17.
func TestMergeToolObservations(t *testing.T) {
	observed := &driver.Usage{Tools: map[string]int{"manager.list": 2, "manager.send": 1},
		MCP: &driver.MCPUsage{Results: 3, ResultBytes: 120}}
	for _, final := range []*driver.Usage{{}, {Tools: map[string]int{"manager.list": 1, "manager.send": 1}}} {
		mergeObservations(final, observed)
		if final.Tools["manager.list"] != 2 || final.Tools["manager.send"] != 1 || final.MCP.ResultBytes != 120 {
			t.Fatal(final)
		}
	}
}

// A running reading lands only after a later model call or when the
// counters break. It is marked partial and keeps the request sizes and the
// tool and MCP counts the MCP server recorded.
// Verifies: F2.17.
func TestAdvanceMeter(t *testing.T) {
	cost, size := 0.5, int64(40)
	stored := &driver.Usage{PromptBytes: 3, ModelCalls: 2, Tools: map[string]int{"manager.send": 1}, MCP: &driver.MCPUsage{Results: 1}}
	if advance(stored, driver.Usage{ModelCalls: 2, Tokens: &driver.Tokens{Input: 9}}) || stored.Tokens != nil ||
		advance(nil, driver.Usage{ModelCalls: 1}) {
		t.Fatal("replaced a reading without a later model call")
	}
	later := driver.Usage{ModelCalls: 3, Tokens: &driver.Tokens{Input: 7, Output: 2}, CostUSD: &cost, ContextTokens: &size,
		Tools: map[string]int{"manager.list": 5}}
	if !advance(stored, later) || stored.Tokens.Input != 7 || *stored.CostUSD != cost || *stored.ContextTokens != size ||
		stored.ContextLimit != nil || stored.PromptBytes != 3 || len(stored.Tools) != 1 || stored.MCP.Results != 1 ||
		!stored.Partial {
		t.Fatal(stored)
	}
	broken := driver.Usage{ModelCalls: 3, InvalidCounters: true, CostUSD: &cost}
	if !advance(stored, broken) || stored.Tokens != nil || !stored.InvalidCounters || advance(stored, broken) ||
		advance(stored, later) {
		t.Fatal("stale counters after a broken usage event", stored)
	}
}

// A themed session's footer holds the meter's measured values on one
// line set apart by middle dots, the tokens with the share read from the
// cache, and always the time the turn took.
// Verifies: S1.13.1.
func TestFooter(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	n := func(v int64) *int64 { return &v }
	fresh, read, written := int64(4000), int64(36000), int64(1000)
	cost, large := 0.0412, 12.5
	for _, tc := range []struct {
		p    Process
		want string
	}{
		{Process{Started: now.Add(-125 * time.Second), Usage: &driver.Usage{ModelCalls: 3, CostUSD: &cost,
			ContextTokens: n(18234), ContextLimit: n(200000), Tokens: &driver.Tokens{Input: fresh + read + written, Output: 500, CacheRead: &read, CacheWrite: &written}}},
			"3 calls · context 18.2K · 41.5K tokens, 87% cached · est $0.0412 · 2m05s"},
		{Process{Started: now.Add(-5 * time.Second), Usage: &driver.Usage{}}, "5s"},
		{Process{Started: now.Add(-3 * time.Second)}, "3s"},
		{Process{Started: now.Add(-61 * time.Minute), Usage: &driver.Usage{ModelCalls: 1, InvalidCounters: true, ContextLimit: n(1_000_000)}}, "1 call · 1h01m"},
		{Process{Started: now, Usage: &driver.Usage{ModelCalls: 1234, ContextTokens: n(999_960), CostUSD: &large,
			Tokens: &driver.Tokens{Input: 2_500_000_000, Output: 10}}}, "1234 calls · context 1M · 2.5G tokens · est $12.50 · 0s"},
	} {
		if got := tc.p.footer(now); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

// A model task sees only measured values, in compact units, and always
// its elapsed time. An unreadable record gives no meter.
// Verifies: F1.22.
func TestMeterLine(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	n := func(v int64) *int64 { return &v }
	// Usage.report counts cache reads and writes inside Input, never beside it.
	fresh, read, written := int64(4000), int64(36000), int64(1000)
	cost, large := 0.0412, 12.5
	left, gone := now.Add(7*time.Minute+55*time.Second), now.Add(-time.Second)
	for _, tc := range []struct {
		p    Process
		want string
	}{
		{Process{Started: now.Add(-125 * time.Second), Deadline: &left, Usage: &driver.Usage{ModelCalls: 3, CostUSD: &cost,
			ContextTokens: n(18234), ContextLimit: n(200000), Tokens: &driver.Tokens{Input: fresh + read + written, Output: 500, CacheRead: &read, CacheWrite: &written}}},
			"Manager meter: 3 model calls, context 18.2K of 200K, 41.5K tokens (36K cached), est $0.0412, 2m05s elapsed, 7m55s left"},
		{Process{Started: now.Add(-5 * time.Second), Usage: &driver.Usage{}}, "Manager meter: 5s elapsed"},
		{Process{Started: now.Add(-61 * time.Minute), Deadline: &gone, Usage: &driver.Usage{ModelCalls: 1, InvalidCounters: true,
			ContextLimit: n(1_000_000)}}, "Manager meter: 1 model call, context limit 1M, 1h01m elapsed, 0s left"},
		{Process{Started: now, Usage: &driver.Usage{ModelCalls: 1234, ContextTokens: n(999_960), CostUSD: &large,
			Tokens: &driver.Tokens{Input: 2_500_000_000, Output: 10}}}, "Manager meter: 1234 model calls, context 1M, 2.5G tokens, est $12.50, 0s elapsed"},
	} {
		if got := tc.p.meterLine(now); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "registry.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if line := (messenger{host: &Host{home: home}, name: "runner", id: "X"}).gauge(); line != "" {
		t.Fatal("meter from an unreadable registry", line)
	}
}

// The result names the copy that the task's first shell command kept
// behind its branch once the tool server observes it, even for a run with
// no usage yet, and has no copy field before.
// Verifies: S1.21.4.
func TestObserveCopy(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	h, err := Open(home, filepath.Join(home, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := agent.Load("../examples/team/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const name = "alice-dev"
	p := Process{ID: rand.Text(), Actor: name, Status: "running", Definition: c.Actors[name], Revision: 1}
	if err := h.save(&Registry{Team: c.Team, Revision: 1, Processes: []Process{p}}); err != nil {
		t.Fatal(err)
	}
	owner, err := h.lease(name)
	if err != nil || owner == nil {
		t.Fatal(err)
	}
	defer owner.Close()
	result := func() string {
		t.Helper()
		r, err := h.Snapshot()
		if err != nil || len(r.Processes) != 1 {
			t.Fatal(err)
		}
		var res TaskResponse
		res.bind(r.Processes[0])
		data, _ := json.Marshal(res)
		return string(data)
	}
	if got := result(); strings.Contains(got, `"copy"`) {
		t.Fatal(got)
	}
	kept := services.Copy{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40), Kept: "diverged"}
	messenger{host: h, name: name, id: p.ID}.observe(services.Observation{Copy: &kept})
	if got := result(); !strings.Contains(got, `"copy":{"base":"`+kept.Base+`","head":"`+kept.Head+`","kept":"diverged"}`) {
		t.Fatal(got)
	}
}
