package direct

import (
	"unicode/utf8"

	gohand "github.com/SARTHAK2511/GoHand"
	"manager/internal/harness"
)

// Partial marks a Manager replay, not the native client's full model input.
type ContextBudget struct {
	gohand.ContextBudget
	ReplayEditing            string // local capability; not sent to providers
	Window                   int64
	Effort                   string
	EstimatedWindow, Partial bool
}

func replayBudget(history harness.Context, note, prompt string, results []harness.Result) ContextBudget {
	size := func(s string) int { return (utf8.RuneCountInString(s) + 3) / 4 }
	b := ContextBudget{Partial: true}
	seen := make(map[string]bool)
	add := func(prompt, answer string, results []harness.Result) {
		b.Conversation += size(prompt) + size(answer)
		for _, r := range results {
			c := r.Call
			n := size(r.Output)
			b.Tools += size(c.Name) + size(c.Description) + size(c.Input) + size(c.Progress) + n
			if n >= 128 {
				if seen[r.Output] {
					b.Repeated += n
				}
				seen[r.Output] = true
			}
		}
	}
	for _, x := range history {
		add(x.Prompt, x.Answer, x.Results)
	}
	b.History = b.Total()
	b.Notes = size(note)
	add(prompt, "", results)
	return b
}
