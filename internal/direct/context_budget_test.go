package direct

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

func TestRequestContextBudget(t *testing.T) {
	c, n := testEngine(t, func(i int, body string) string {
		if strings.Contains(body, "ContextBudget") {
			t.Error("sent telemetry")
		}
		switch i {
		case 1:
			return batch("a", "b")
		case 2:
			return batch("replace")
		case 3:
			return historyCall(`{"ref":"m1"}`)
		}
		return doneReply
	})
	c.live = true
	c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
		if s == "replace" {
			return "ok", os.WriteFile(filepath.Join(c.Boundaries.TranscriptDir, "context.txt"), []byte("verified note"), 0600)
		}
		return strings.Repeat("report data ", 200), nil
	}}
	var got []ContextBudget
	c.report = func(u Update) {
		if u.Budget != nil {
			got = append(got, *u.Budget)
		}
	}
	if _, err := c.submitEngine(t.Context(), "inspect"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || n.Load() != 4 || got[0].Window != 8192 || got[0].Setup == 0 || got[0].Conversation == 0 || got[0].Notes != 0 || got[1].Repeated < 500 || got[2].Repeated != 0 || got[2].Notes == 0 || got[2].Revisions != 1 || got[2].History < got[1].History || got[2].Total() >= got[1].Total() || got[3].Tools <= got[2].Tools {
		t.Fatalf("%+v", got)
	}
}

func TestPartialContextBudget(t *testing.T) {
	r := harness.Result{Output: strings.Repeat("☀", 512)}
	b := replayBudget(harness.Context{{Prompt: "task", Answer: "done", Results: []harness.Result{r}}}, "note", "next", []harness.Result{r})
	if !b.Partial || b.History != 130 || b.Repeated != 128 || b.Total() != 260 || b.Notes != 1 {
		t.Fatalf("%+v", b)
	}
}
