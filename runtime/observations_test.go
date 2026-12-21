package runtime

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

// A turn's meter says, after the lead's own numbers and apart from them,
// what the replies under it used at any depth: tokens and cost as daily
// limits count them, at least where a reply has no reading or a cut one,
// and for how many replies the cost is known. A turn without replies
// prints today's line, and a non-terminal one its own.
// Verifies: S1.13.1.
func TestTeammateMeter(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	n := func(v int64) *int64 { return &v }
	lead, leadCost, cheap, coderCost := int64(3100), 0.0476, 0.0035, 0.1485
	// The example of the ask: 7.9K tokens of which 3.1K cached, in 20s.
	ended := now.Add(20 * time.Second)
	turn := Process{ID: "LEAD", Started: now, Ended: &ended, Status: "succeeded", Usage: &driver.Usage{ModelCalls: 2, CostUSD: &leadCost,
		ContextTokens: n(4000), Tokens: &driver.Tokens{Input: 7000, Output: 900, CacheRead: &lead}}}
	usage := func(tokens int64, cost *float64) *driver.Usage {
		return &driver.Usage{ModelCalls: 1, Tokens: &driver.Tokens{Input: tokens - 100, Output: 100}, CostUSD: cost}
	}
	reply := func(id, parent string, u *driver.Usage) Process {
		return Process{ID: id, ParentID: parent, From: "terminal", Status: "succeeded", Started: now, Ended: &ended, Usage: u}
	}
	full := reply("C1", "LEAD", usage(30000, &coderCost))
	nested := reply("C2", "C1", usage(1200, &cheap))
	chatgpt := reply("C3", "LEAD", usage(10000, nil))
	cut := reply("C4", "LEAD", usage(5000, &cheap))
	cut.Status, cut.EndedBySender, cut.Usage.Partial = "stopped", true, true
	lost := reply("C5", "LEAD", nil)
	lost.Status = "failed"
	crashed := reply("C6", "LEAD", usage(9000, &cheap))
	crashed.Status, crashed.Usage.Partial = "exited", true
	running := reply("C7", "LEAD", usage(2000, &cheap))
	running.Status, running.Ended = "running", nil
	cutFree := reply("C8", "LEAD", usage(5000, nil))
	cutFree.Status, cutFree.EndedBySender, cutFree.Usage.Partial = "stopped", true, true
	other := reply("X", "ELSEWHERE", usage(9000, &cheap))
	const plain = "Manager meter: 2 model calls, context 4K, 7.9K tokens (3.1K cached), est $0.0476, 20s elapsed"
	const themed = "2 calls · context 4K · 7.9K tokens, 39% cached · est $0.0476 · 20s"
	for _, tc := range []struct {
		name    string
		replies []Process
		want    string
	}{
		{"none", []Process{other}, ""},
		{"full", []Process{full, nested}, "2 replies, 31.2K tokens, est $0.1520"},
		{"partial", []Process{full, cut}, "2 replies, at least 35K tokens, est at least $0.1520"},
		{"no cost", []Process{full, chatgpt}, "2 replies, 40K tokens, est $0.1485 for 1 of 2"},
		{"mix", []Process{full, nested, chatgpt, cut, lost, crashed}, "6 replies, at least 46.2K tokens, est at least $0.1555 for 3 of 6"},
		{"no reading", []Process{full, lost}, "2 replies, at least 30K tokens, est at least $0.1485 for 1 of 2"},
		{"active", []Process{full, running}, "2 replies, at least 30K tokens, est at least $0.1485 for 1 of 2"},
		{"unfinished", []Process{full, crashed}, "2 replies, at least 30K tokens, est at least $0.1485 for 1 of 2"},
		{"cut, no cost", []Process{full, cutFree}, "2 replies, at least 35K tokens, est at least $0.1485 for 1 of 2"},
		{"no readings", []Process{lost, crashed}, "2 replies, tokens unknown, cost unknown"},
	} {
		line, footer := Registry{Processes: append([]Process{turn}, tc.replies...)}.meters("LEAD")
		wantLine, wantFooter := plain, themed
		if tc.want != "" {
			wantLine += "; teammates: " + tc.want
			wantFooter += "\nteammates: " + strings.ReplaceAll(tc.want, ", ", " · ")
		}
		if line != wantLine || footer != wantFooter {
			t.Errorf("%s:\n got %q\n     %q\nwant %q\n     %q", tc.name, line, footer, wantLine, wantFooter)
		}
		// The themed form fits 100 columns, each of its lines.
		for l := range strings.SplitSeq(footer, "\n") {
			if utf8.RuneCountInString(l) > 100 {
				t.Errorf("%s: %d columns in %q", tc.name, utf8.RuneCountInString(l), l)
			}
		}
	}
	// A loop of parent IDs back to the turn counts each Process once, and
	// never the turn as its own reply.
	looped := turn
	looped.ParentID = "L1"
	if _, footer := (Registry{Processes: []Process{looped, reply("L1", "LEAD", usage(1000, &cheap))}}).meters("LEAD"); !strings.HasSuffix(footer,
		"\nteammates: 1 reply · 1K tokens · est $0.0035") {
		t.Error(footer)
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

// Verifies: S1.9.4.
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
