package cli

import (
	"fmt"
	"strings"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Keep only the most recent working request and counters. No tool arguments,
// response text, or references to a mutable engine cross this boundary.
type budgetView struct {
	sample                  *direct.ContextBudget
	replay                  direct.ReplayHint
	reported                harness.Tokens
	delta                   int
	comparable, summarizing bool
	reads, summaries        int
}

func (v *budgetView) observe(u direct.Update) {
	if u.Call != nil && u.Call.Name == "history" {
		v.reads++
	}
	if u.Replay != nil {
		v.replay = *u.Replay
	}
	if u.RequestStart {
		v.replay = direct.ReplayHint{}
		v.summarizing = u.Budget != nil && u.Budget.SummaryRequest
		if v.summarizing {
			v.summaries++
			return
		}
		v.comparable = v.sample != nil && u.Budget != nil
		if v.comparable {
			v.delta = u.Budget.Total() - v.sample.Total()
		}
		v.sample = u.Budget
		v.reported = harness.Tokens{}
	}
	if u.Usage != nil && !v.summarizing && v.sample != nil {
		v.reported = *u.Usage
	}
}

func (v *budgetView) detailLines() []string {
	b := v.sample
	if b == nil {
		return nil
	}
	label := "Working input"
	if b.Partial {
		label = "Manager replay"
	}
	lines := []string{fmt.Sprintf("%s ~%d tokens", label, b.Total()), fmt.Sprintf("Chat ~%d · Tools ~%d", b.Conversation, b.Tools), fmt.Sprintf("Setup ~%d · Notes ~%d", b.Setup, b.Notes)}
	if b.Repeated > 0 {
		lines = append(lines, fmt.Sprintf("Repeated results ~%d", b.Repeated))
	}
	if v.comparable {
		lines = append(lines, fmt.Sprintf("Change ~%+d this request", v.delta))
	}
	return lines
}

func (d *harnessView) budgetReport() string {
	v := &d.activity.budget
	b := v.sample
	var out strings.Builder
	out.WriteString(d.cache.report())
	if b == nil {
		out.WriteString("No request breakdown yet. Counts begin with the next model request in this chat.\n")
		if d.meter.Input > 0 {
			fmt.Fprintf(&out, "Last reported input: %d tokens\n", d.meter.Input)
		}
		return out.String()
	}
	turn := "this turn"
	if d.activity.elapsed > 0 {
		turn = "last turn"
	}
	fmt.Fprintf(&out, "Latest working request · %s\n", turn)
	if b.ReplayEditing != "" {
		fmt.Fprintf(&out, "Replay edits: %s\n", b.ReplayEditing)
	}
	if b.Effort != "" {
		fmt.Fprintf(&out, "Requested effort: %s\n", b.Effort)
	}
	if v.reported.Output > 0 {
		label := "Output"
		if d.session.Connection == "Claude" {
			label = "Claude turn output"
		}
		fmt.Fprintf(&out, "%s: %d tokens", label, v.reported.Output)
		if v.replay.ReasoningKnown {
			fmt.Fprintf(&out, " (includes %d reasoning)", v.replay.Reasoning)
		}
		out.WriteByte('\n')
	}
	if v.reported.Input > 0 {
		label := "Reported input"
		if d.session.Connection == "Claude" {
			label = "Claude turn input (not window usage)"
		}
		fmt.Fprintf(&out, "%s: %d tokens\n", label, v.reported.Input)
		if v.reported.CacheKnown && v.reported.Cached <= v.reported.Input {
			fmt.Fprintf(&out, "Includes %d cached · %d fresh\n", v.reported.Cached, v.reported.Input-v.reported.Cached)
		}
	} else {
		out.WriteString("Reported input: not available yet\n")
	}
	if b.Window > 0 && d.session.Connection != "Claude" {
		label := "Model window"
		if b.EstimatedWindow {
			label = "Catalog window (estimate)"
		}
		fmt.Fprintf(&out, "%s: %d tokens\n", label, b.Window)
	}
	if note := v.replay.Explain(); note != "" {
		fmt.Fprintf(&out, "\n%s\n", note)
	}
	fmt.Fprintf(&out, "\n%s\n", strings.Join(v.detailLines(), "\n"))
	if b.Partial {
		fmt.Fprintf(&out, "Of which prior exchanges ~%d\n", b.History)
	} else {
		fmt.Fprintf(&out, "\nOriginal history ~%d tokens · overlaps input\nTracked revisions: %d\n", b.History, b.Revisions)
	}
	fmt.Fprintf(&out, "History calls: %d · Summary requests: %d\n", v.reads, v.summaries)
	out.WriteString("\n~ Rough content estimates, about 4 characters per token. Tool calls and results count together. Repeated counts extra copies of identical large text results (128+ estimated tokens), already in Tools. Notes count tracked replacements, not understanding.\n")
	if b.Partial {
		out.WriteString("Only Manager-visible replay and known setup are counted. Native client activity and framing are excluded.\n")
	} else {
		out.WriteString("Request framing and provider internals are excluded. Images use a rough allowance.\n")
	}
	out.WriteString("\n/context · working replay   /context full · original exchanges")
	return out.String()
}
