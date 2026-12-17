package runtime

import (
	"strings"
	"testing"
	"time"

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

// Verifies: S1.9.2.
func TestShellFeedback(t *testing.T) {
	m := messenger{}
	if m.ShellFeedback() != "" {
		t.Fatal("direct workflow added a warning")
	}
	m.feedback = &shellFeedback{started: time.Now()}
	if m.ShellFeedback() != "" {
		t.Fatal("unlimited task warned")
	}
	m.feedback.limit = 90 * time.Second
	if m.ShellFeedback() != "" {
		t.Fatal("enough time for a full command")
	}
	m.feedback.started = time.Now().Add(-80 * time.Second)
	if got := m.ShellFeedback(); !strings.HasSuffix(got, " left for this task]") {
		t.Fatal(got)
	}
	if m.ShellFeedback() != "" {
		t.Fatal("duplicate deadline warning")
	}
	m.review = true
	m.feedback = &shellFeedback{started: time.Now(), limit: 60 * time.Second}
	if m.ShellFeedback() == "" {
		t.Fatal("review commands can run for 90s")
	}
}
