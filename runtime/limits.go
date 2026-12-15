package runtime

import (
	"time"

	"manager/agent"
)

// limit runs before driver preparation and again under the reservation
// lock. Completed usage belongs to the UTC date on which the task began.
// Satisfies: F1.14.
func (r Registry) limit(name string, now time.Time) string {
	a := r.Actors[name]
	if !a.Agent.ModelTask() && a.Agent.Driver != "cortexos" {
		return ""
	}
	start := now.UTC().Truncate(24 * time.Hour)
	if reason := r.checkLimits(r.Limits, "", start); reason != "" {
		return reason
	}
	return r.checkLimits(a.Limits, name, start)
}

// cut reports a reply to a message that its sender's end stopped, as its
// Process records: the stop path when the sender's call ends, or a forced
// stop, such as a second Ctrl-C, just before it kills the run. Its sender
// chose when it ended, not the task, so its daily limits count the usage
// its meter measured until then, and a call the cut left without its
// final count counts no more. That undercounts: at most the one model
// call that was running when the sender ended goes uncounted, and the
// teammate cannot end its sender's call: the operator, the application,
// or the sender's own deadline or engine does. The other way, one
// cut would refuse every task of the Actor that day. A reply that ended
// any other way, a crash that recovery found or a manager stop among
// them, keeps the fail-closed rule of every task.
// Satisfies: F1.14.
func (p Process) cut() bool {
	return p.From != "" && p.EndedBySender
}

func (r Registry) checkLimits(l *agent.Limits, actor string, start time.Time) string {
	if l == nil || (l.Tokens == nil && l.Cost == nil && l.Concurrency == nil) {
		return ""
	}
	active := 0
	var tokens int64
	var usd float64
	var missingTokens, missingCost bool
	for _, p := range r.Processes {
		a := p.Definition.Agent
		if (actor != "" && actor != p.Actor) || p.RequestID == "" || (!a.ModelTask() && a.Driver != "cortexos") {
			continue
		}
		if p.active() {
			active++
			continue
		}
		if p.Started.Before(start) || !p.Started.Before(start.Add(24*time.Hour)) {
			continue
		}
		// A partial reading is all that is left of a task that ended without
		// its final write. It is a gap, not a measurement, except for a
		// reply its sender's end cut short: it counts what was measured.
		if p.cut() {
			if p.Usage != nil && p.Usage.Tokens != nil {
				tokens += p.Usage.Tokens.Input + p.Usage.Tokens.Output
			}
			if p.Usage != nil && p.Usage.CostUSD != nil {
				usd += *p.Usage.CostUSD
			}
			continue
		}
		if p.Usage == nil || p.Usage.Tokens == nil || p.Usage.Partial {
			missingTokens = true
		} else {
			tokens += p.Usage.Tokens.Input + p.Usage.Tokens.Output
		}
		if p.Usage == nil || p.Usage.CostUSD == nil || p.Usage.Partial {
			missingCost = true
		} else {
			usd += *p.Usage.CostUSD
		}
	}
	switch {
	case l.Concurrency != nil && active >= *l.Concurrency:
		return "concurrency_limit"
	case l.Tokens != nil && tokens >= *l.Tokens:
		return "token_limit"
	case l.Cost != nil && usd >= *l.Cost:
		return "cost_limit"
	case l.Tokens != nil && missingTokens:
		return "tokens_unavailable"
	case l.Cost != nil && missingCost:
		return "cost_unavailable"
	}
	return ""
}
