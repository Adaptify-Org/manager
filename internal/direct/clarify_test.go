package direct

import (
	"context"
	"manager/internal/harness"
	"strings"
	"testing"
	"time"
)

// Verifies: S2.7.6. A question never runs a shell or passes a provider
// supplied command to Manager; mixed batches are rejected before dispatch.
func TestClarification(t *testing.T) {
	for _, mode := range []string{"yes", "no", "mixed", "headless", "cancel", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			const ask = `{"id":"q","type":"function","function":{"name":"ask_user","arguments":"{\"question\":\"Keep the old layout?\"}"}}`
			c, n := testEngine(t, func(i int, body string) string {
				if i == 1 {
					if strings.Contains(body, "ask_user") == (mode == "headless") {
						t.Error("wrong tool set")
					}
					call := ask
					if mode == "invalid" {
						call = strings.Replace(call, "Keep the old layout?", "", 1)
					}
					if mode == "mixed" {
						return strings.Replace(batch("never"), `"tool_calls":[`, `"tool_calls":[`+call+`,`, 1)
					}
					return `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[` + call + `]},"finish_reason":"tool_calls"}]}`
				}
				if i != 2 || !strings.Contains(body, "Keep the old layout?") || !strings.Contains(body, map[string]string{"no": "No", "yes": "Yes"}[mode]) {
					t.Error("missing answer")
				}
				return doneReply
			})
			c.live = true
			c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("ran shell"); return "", nil }}
			if mode != "headless" {
				c.terminal = func(context.Context, *Chat) error { return nil }
			}
			ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
			defer stop()
			asked := 0
			result, err := (&Chat{c: c}).Submit(ctx, "choose", func(u Update) {
				if q := u.Clarify; q != nil {
					asked++
					if q.Question != "Keep the old layout?" {
						t.Error(q.Question)
					}
					if mode == "cancel" {
						stop()
						return
					}
					q.Answer(mode == "yes")
					q.Answer(mode != "yes")
				}
			})
			if mode == "yes" || mode == "no" {
				if err != nil || n.Load() != 2 || asked != 1 || result != "finished" || len(c.Context) != 1 || c.Context[0].Results[0].Call.Name != "ask_user" {
					t.Fatal(err, n.Load(), asked, result)
				}
			} else if err == nil || n.Load() != 1 || asked != 0 && mode != "cancel" {
				t.Fatal(mode, err, n.Load(), asked)
			}
		})
	}
}
