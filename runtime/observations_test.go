package runtime

import (
	"testing"

	"manager/internal/driver"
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
