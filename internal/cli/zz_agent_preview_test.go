package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Scratch preview, not part of the suite. Run with AGENT_PREVIEW=1.
func TestZZAgentPreview(t *testing.T) {
	if os.Getenv("AGENT_PREVIEW") == "" {
		t.Skip()
	}
	w, h := 120, 34
	render := func(title string, running, details bool) {
		a, s := testApp(t)
		s.SetSize(w, h)
		c := a.partner
		ch := c.chat
		d := ch.direct
		d.dock = &signatureView{page: "context", live: true}
		ch.turns = []chatTurn{{Prompt: "check", Reply: "The code checks out."}}
		ch.run = &centerTask{prompt: "why are we on this branch", status: "Waiting for model"}
		ch.started = time.Now().Add(-185 * time.Second)
		step := func(desc, progress string, code int, ago time.Duration) {
			ch.updateHarness(harnessEvent{Update: direct.Update{RequestStart: true}})
			ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Name: "shell", Description: desc, Progress: progress}, Usage: &harness.Tokens{Input: 48211, Window: 200000, Cached: 41000, CacheKnown: true}}})
			d.activity.active.started = time.Now().Add(-ago)
			ch.updateHarness(harnessEvent{Update: direct.Update{ToolDone: true, ShellExit: &code}})
		}
		step("Read working note and check repo state", "", 0, 2*time.Second)
		step("List Makefile targets and count of changed files", "", 0, time.Second)
		step("", "", 0, time.Second)
		step("Run gofmt, build and vet", "The build fails on a stale copy under bin/; I'm checking whether it is tracked.", 0, 14*time.Second)
		step("Inspect the bin/lazy-impl directory that breaks the build pattern", "", 0, time.Second)
		step("Vet and test the real packages (no race first, for speed)", "", 1, 112*time.Second)
		ch.updateHarness(harnessEvent{Update: direct.Update{RequestStart: true}})
		if running {
			ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Name: "shell", Description: "Race tests: manager/tests in background, the rest in foreground", Progress: "Real packages pass vet and plain tests. Running the race detector next; this takes about two minutes."}}})
			d.activity.active.started = time.Now().Add(-37 * time.Second)
		} else {
			ch.updateHarness(harnessEvent{Update: direct.Update{Text: "done"}})
			d.activity.elapsed = 185 * time.Second
			ch.run = nil
		}
		d.agentDetails = details
		a.draw()
		pane, _ := c.panel(w)
		var b strings.Builder
		fmt.Fprintf(&b, "===== %s (panel %d cols) =====\n", title, pane.panelWidth)
		for y := 0; y < h; y++ {
			b.WriteString("|")
			for x := pane.right; x < pane.right+pane.panelWidth; x++ {
				r, _, _, _ := s.GetContent(x, y)
				b.WriteRune(r)
			}
			b.WriteString("|\n")
		}
		fmt.Print(b.String())
	}
	render("running · summary", true, false)
	render("running · details", true, true)
	render("idle · summary", false, false)
}
