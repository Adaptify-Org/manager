package loop

import (
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/compaction"
)

// ContextBudget is a count-only observation, never replay data or provider usage.
// History and Repeated overlap the working view; neither is additional input.
type ContextBudget struct {
	Setup, Conversation, Tools, Notes int
	History, Repeated, Revisions      int
	SummaryRequest                    bool
}

func (b ContextBudget) Total() int { return b.Setup + b.Conversation + b.Tools + b.Notes }

// The runtime items preserve edit provenance across native provider formats.
// Transport framing, private provider state and billing are not estimated here.
func (a *Agent) contextBudget() ContextBudget {
	h := a.host
	if a.summaryReq != nil {
		return ContextBudget{SummaryRequest: true}
	}
	b := ContextBudget{Setup: compaction.Estimate(a.prompt) + compaction.Estimate(a.toolSpecs), Revisions: len(h.log.Revisions)}
	seen := make(map[string]bool)
	for _, item := range a.items {
		m, _ := asObj(item)
		role := get(m, "role")
		content := get(m, "content")
		// Only runtime-linked replacements count as derived notes. Normal
		// assistant messages and user-authored summary tags are not evidence.
		if strings.HasPrefix(h.log.refs[item], "r") && (role == "assistant" || role == "user") && get(m, "tool_calls") == nil {
			b.Notes += compaction.Estimate(content)
			continue
		}
		switch get(m, "type") {
		case "function_call_output":
			b.output(seen, get(m, "output"))
			continue
		case "function_call":
			b.Tools += compaction.Estimate(item)
			continue
		}
		if role == "tool" {
			b.output(seen, content)
			continue
		}
		b.Tools += compaction.Estimate(get(m, "tool_calls"))
		if blocks, ok := content.([]any); ok {
			for _, block := range blocks {
				o, _ := asObj(block)
				switch get(o, "type") {
				case "tool_result":
					b.output(seen, get(o, "content"))
				case "tool_use":
					b.Tools += compaction.Estimate(block)
				default:
					b.Conversation += compaction.Estimate(block)
				}
			}
		} else {
			b.Conversation += compaction.Estimate(content)
		}
	}
	// The archive normally only grows. Count each newly archived item once
	// per submission rather than scanning the old transcript on every call.
	if h.budgetEnd > len(h.archive) {
		h.budgetEnd, h.budgetHistory = 0, 0
	}
	for _, item := range h.archive[h.budgetEnd:] {
		h.budgetHistory += compaction.Estimate(item)
	}
	h.budgetEnd = len(h.archive)
	b.History = h.budgetHistory
	return b
}

func (b *ContextBudget) output(seen map[string]bool, v any) {
	n := compaction.Estimate(v)
	b.Tools += n
	if text, ok := v.(string); ok && n >= 128 {
		if seen[text] {
			b.Repeated += n
		}
		seen[text] = true
	}
}
