package cli

import (
	"strings"
	"testing"
	"time"

	"manager/internal/direct"
	"manager/internal/harness"
)

func TestContextBudgetInspector(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	press(c, "/context budget\r")
	if ch.inspect == nil || !strings.Contains(d.inspection, "No request breakdown") {
		t.Fatal(d.inspection)
	}
	press(c, "\x1b")
	ch.run = &centerTask{status: "Preparing request", prompt: "private prompt"}
	ch.started = time.Now()
	update := func(u direct.Update) { ch.updateHarness(harnessEvent{Update: u}) }
	b := direct.ContextBudget{ReplayEditing: "group references · after tool batch", Window: 8192, EstimatedWindow: true}
	b.Tools = 800
	b.Setup = 300
	b.Conversation = 100
	b.History = 2000
	update(direct.Update{RequestStart: true, Budget: &b})
	update(direct.Update{Call: &harness.Call{Name: "history", Input: "private query"}, Usage: &harness.Tokens{Input: 1950}})
	update(direct.Update{ToolDone: true})
	summary := direct.ContextBudget{}
	summary.SummaryRequest = true
	update(direct.Update{RequestStart: true, Budget: &summary})
	if ch.run.status != "Compacting context" || d.activity.budget.sample != &b {
		t.Fatal(ch.run.status)
	}
	next := b
	next.Notes = 100
	next.Tools = 400
	next.Repeated = 180
	next.Revisions = 1
	update(direct.Update{RequestStart: true, Budget: &next})
	if strings.Contains(d.budgetReport(), "1950") {
		t.Fatal("stale provider input")
	}
	update(direct.Update{Usage: &harness.Tokens{Input: 990, CacheKnown: true, Cached: 550}})
	d.agentDetails = true
	press(c, "/inspect\r")
	if got := screenText(t, c, 120, 28); !strings.Contains(got, "Working input ~900") || !strings.Contains(got, "Change ~-300") {
		t.Fatal(got)
	}
	press(c, "\x1b/context budget\r")
	if ch.inspect == nil || d.session.Pending() != 0 || len(d.commands) != 0 {
		t.Fatal("not a local inspection")
	}
	for _, want := range []string{"Replay edits: group references · after tool batch", "Reported input: 990", "550 cached", "Catalog window (estimate): 8192", "Chat ~100 · Tools ~400", "Repeated results ~180", "Original history ~2000", "History calls: 1 · Summary requests: 1"} {
		if !strings.Contains(d.inspection, want) {
			t.Fatalf("missing %s: %s", want, d.inspection)
		}
	}
	if strings.Contains(d.inspection, "private") {
		t.Fatal("exposed content")
	}
	d.session.Connection = "Claude"
	next.Partial = true
	if strings.Contains(d.contextLine(60), "%") || !strings.Contains(d.budgetReport(), "not window usage") {
		t.Fatal("used aggregate input as a window")
	}
}

func TestReplayHintBudget(t *testing.T) {
	a, _ := testApp(t)
	d := a.partner.chat.direct
	b := direct.ContextBudget{}
	b.Conversation = 100000
	b.Effort = "high"
	d.activity.budget.observe(direct.Update{RequestStart: true, Budget: &b})
	d.activity.budget.observe(direct.Update{Usage: &harness.Tokens{Output: 1400}})
	d.activity.budget.observe(direct.Update{Replay: &direct.ReplayHint{ReasoningKnown: true, Reasoning: 1100, Input: 100000, Cached: 96000, TwiceK: 38, Basis: "Codex credits proxy, not plan usage"}})
	for _, want := range []string{"Requested effort: high", "Output: 1400 tokens (includes 1100 reasoning)", "cheaper from call 5", "K=19", "not plan usage"} {
		if !strings.Contains(d.budgetReport(), want) {
			t.Fatal(want, d.budgetReport())
		}
	}
	d.activity.budget.observe(direct.Update{RequestStart: true, Budget: &b})
	if strings.Contains(d.budgetReport(), "cheaper from call 5") {
		t.Fatal("stale hint")
	}
}
