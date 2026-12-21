package loop

import "github.com/SARTHAK2511/GoHand/internal/compaction"

// newSummaryRequest is SummaryRequest.__init__: a view of the agent with its own request input (a copy of the
// config, no items, the compaction system prompt, no tools, no request ends) that shares everything else with the
// real agent. SummaryRequest.__getattr__ is the view methods without an override (they read the agent), and
// __setattr__ is the rule in setRequestEnds and the provider adapters (an attribute the request owns is written to
// the request, any other, such as the active stream that Agent.cancel() must reach, to the agent).
func newSummaryRequest(a *Agent) *view {
	return &view{a: a, ov: &viewOverride{cfg: copyObj(a.cfg), prompt: compaction.System, tools: []any{}}}
}
