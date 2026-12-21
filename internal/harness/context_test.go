package harness

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func historyFixture() Context {
	return Context{{Prompt: "old", Answer: strings.Repeat("é", 128)}, {Prompt: "recent", Answer: "keep"}}
}

// Verifies: S2.7.6.
func TestWorkingView(t *testing.T) {
	h := Harness{Context: historyFixture(), Boundaries: Boundaries{MaxToolCalls: 2, AllowCompact: true}}
	if got := h.View().Bytes(); got != 269 {
		t.Fatal(got)
	}
	h.Model = func(_ context.Context, r Request) (Decision, error) {
		if r.Prompt != "current" {
			t.Fatal("lost current prompt")
		}
		if len(r.Results) == 0 {
			if !slices.Equal(r.Tools, []string{CompactTool}) || len(r.Signals) != 0 {
				t.Fatal(r)
			}
			return Decision{Call: &Call{Name: CompactTool, Input: "1 summary"}}, nil
		}
		if len(r.Tools) != 0 || len(r.Signals) != 0 || r.Note != "Earlier assistant note: summary" || !reflect.DeepEqual(r.Context, historyFixture()[1:]) {
			t.Fatal(r)
		}
		if h.View().Note != "" {
			t.Fatal("premature commit")
		}
		return Decision{Answer: "ok"}, nil
	}
	if _, err := h.Turn(t.Context(), "current"); err != nil {
		t.Fatal(err)
	}
	view := h.View()
	if len(view.Context) != 2 || view.Note == "" || len(h.Context) != 3 {
		t.Fatal(view)
	}
	view.Context[0].Prompt = "mutation"
	h.Restore()
	if !reflect.DeepEqual(h.View().Context, append(historyFixture(), Exchange{Prompt: "current", Answer: "ok"})) || h.View().Note != "" {
		t.Fatal("lossy restore")
	}
}

// Verifies: S2.7.6.
func TestContextEditBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, input string }{
		{"editing disabled", "1 short"}, {"no budget", "1 short"}, {"not granted", "1 short"}, {"keep latest", "2 all"}, {"no note", "1"}, {"negative", "-1 no"}, {"too long", "1 " + strings.Repeat("a", 260)}, {"model failure", "1 short"}, {"second edit", "1 short"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Harness{Context: historyFixture(), Boundaries: Boundaries{MaxToolCalls: 2, AllowCompact: true}}
			switch tc.name {
			case "editing disabled":
				h.Boundaries.AllowCompact = false
			case "no budget":
				h.Boundaries.MaxToolCalls = 0
			case "not granted":
				h.Boundaries.Allow = func(Call) bool { return false }
			case "second edit":
				h.Context = append(h.Context, Exchange{Prompt: "latest", Answer: "must keep"})
			}
			original := slices.Clone(h.Context)
			called := 0
			h.Model = func(_ context.Context, r Request) (Decision, error) {
				called++
				if called == 2 && tc.name == "model failure" {
					return Decision{}, errors.New("offline")
				}
				if called > 1 && tc.name != "second edit" || called > 2 {
					t.Fatal("unexpected model request")
				}
				return Decision{Call: &Call{Name: CompactTool, Input: tc.input}}, nil
			}
			if _, err := h.Turn(t.Context(), "test"); err == nil || h.View().Note != "" || !reflect.DeepEqual(h.View().Context, original) {
				t.Fatal("failed edit changed replay", err)
			}
			if (tc.name == "second edit" || tc.name == "model failure") && called != 2 {
				t.Fatal("did not exercise rollback")
			}
		})
	}
}

func TestUsageIsNotEviction(t *testing.T) {
	h := Harness{Context: historyFixture(), last: Tokens{Input: 200, Window: 200}, Boundaries: Boundaries{MaxToolCalls: 1, AllowCompact: true}, Model: func(_ context.Context, r Request) (Decision, error) {
		if len(r.Signals) != 1 || !reflect.DeepEqual(r.Context, historyFixture()) {
			t.Fatal(r)
		}
		return Decision{Answer: "continue"}, nil
	}}
	if _, err := h.Turn(t.Context(), "new"); err != nil || len(h.View().Context) != 3 {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6.
func TestLastInput(t *testing.T) {
	h := Harness{Context: historyFixture(), Boundaries: Boundaries{AllowCompact: true, MaxToolCalls: 1}}
	n := 0
	h.Model = func(_ context.Context, r Request) (Decision, error) {
		n++
		switch n {
		case 1:
			if len(r.Signals) != 0 {
				t.Fatal("unmeasured first prompt", r.Signals)
			}
			return Decision{Call: &Call{Name: CompactTool, Input: "1 summary"}, Tokens: Tokens{Input: 150, Window: 200, EstimatedWindow: true}}, nil
		case 2:
			if !slices.Equal(r.Signals, []string{"Context (last input): 150 / ~200 tokens (catalog)"}) {
				t.Fatal(r.Signals)
			}
			return Decision{Answer: "ok", Tokens: Tokens{Input: 80, Window: 200, EstimatedWindow: true}}, nil
		default:
			if len(r.Signals) != 0 {
				t.Fatal("stale measurement after restoring replay", r.Signals)
			}
			return Decision{Answer: "fine"}, nil
		}
	}
	if _, err := h.Turn(t.Context(), "fold"); err != nil || h.LastInput().Input != 80 {
		t.Fatal(err, h.LastInput())
	}
	h.Restore()
	if _, err := h.Turn(t.Context(), "followup"); err != nil || h.LastInput().Input != 0 {
		t.Fatal(err, h.LastInput())
	}
}

// Verifies: S2.7.6.
func TestPriorResultsAreObservations(t *testing.T) {
	result := Result{Call: Call{Name: "shell", Input: "cat note", ID: "abc"}, Output: "label"}
	h := Harness{Context: Context{{Prompt: "inspect", Answer: "done", Results: []Result{result}}}}
	// The grant is gone; history must neither grant nor execute the shell.
	h.Model = func(_ context.Context, r Request) (Decision, error) {
		if len(r.Tools) != 0 || len(r.Results) != 0 || !slices.Equal(r.Context[0].Results, []Result{result}) {
			t.Fatal(r)
		}
		r.Context[0].Results[0].Output = "changed"
		return Decision{Answer: "label"}, nil
	}
	if _, err := h.Turn(t.Context(), "follow up"); err != nil || h.Context[0].Results[0] != result {
		t.Fatal(err, h.Context)
	}
}
