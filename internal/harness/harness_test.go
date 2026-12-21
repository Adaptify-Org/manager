package harness

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A scripted model makes this example runnable without a provider or login.
func ExampleHarness() {
	h := Harness{
		Model: func(_ context.Context, r Request) (Decision, error) {
			if len(r.Context) > 0 {
				return Decision{Answer: r.Context[0].Answer}, nil
			}
			if len(r.Results) == 0 {
				return Decision{Call: &Call{Name: "read", Input: "incident"}}, nil
			}
			page := r.Results[0].Output
			if slices.Contains(r.Signals, "Pager: 64 bytes max") {
				page, _, _ = strings.Cut(page, "\n")
			}
			return Decision{Answer: page}, nil
		},
		Tools: Tools{"read": func(_ context.Context, key string) (string, error) {
			return "INC-381: 8% errors. Rollback approved. Avery on call.\nSearch control is stable.", nil
		}},
		Signals:    func() []string { return []string{"Pager: 64 bytes max"} },
		Boundaries: Boundaries{MaxToolCalls: 1},
	}
	for _, prompt := range []string{"Write a handoff.", "Repeat it."} {
		answer, err := h.Turn(context.Background(), prompt)
		if err != nil {
			panic(err)
		}
		fmt.Println(answer)
	}
	// Output:
	// INC-381: 8% errors. Rollback approved. Avery on call.
	// INC-381: 8% errors. Rollback approved. Avery on call.
}

func TestTurn(t *testing.T) {
	pressure := []string{"retry pending"}
	h := Harness{
		Context: Context{{Prompt: "prior", Answer: "answer"}},
		Signals: func() []string { return pressure },
		Tools: Tools{"check": func(_ context.Context, input string) (string, error) {
			pressure = nil
			return input + " passed", nil
		}},
		Boundaries: Boundaries{MaxToolCalls: 1},
	}
	calls := 0
	h.Model = func(_ context.Context, r Request) (Decision, error) {
		calls++
		if r.Context[0].Prompt != "prior" {
			t.Fatal("mutated history")
		}
		switch calls {
		case 1:
			if !slices.Equal(r.Tools, []string{"check"}) || !slices.Equal(r.Signals, pressure) {
				t.Fatal(r)
			}
			r.Context[0].Prompt = "rewritten"
			r.Signals[0] = "rewritten"
			if pressure[0] != "retry pending" {
				t.Fatal("mutated signal")
			}
			return Decision{Call: &Call{Name: "check", Input: "test"}}, nil
		case 2:
			if len(r.Signals)+len(r.Tools) != 0 || r.Prompt != "check" || len(r.Results) != 1 || r.Results[0].Output != "test passed" {
				t.Fatal(r)
			}
		case 3:
			if len(r.Results)+len(r.Signals) != 0 || !reflect.DeepEqual(r.Context, Context{{Prompt: "prior", Answer: "answer"}, {Prompt: "check", Answer: "ok", Results: []Result{{Call: Call{Name: "check", Input: "test"}, Output: "test passed"}}}}) {
				t.Fatal(r)
			}
		}
		return Decision{Answer: "ok"}, nil
	}
	for _, prompt := range []string{"check", "what happened?"} {
		if got, err := h.Turn(t.Context(), prompt); err != nil || got != "ok" {
			t.Fatal(got, err)
		}
	}
	if calls != 3 || len(h.Context) != 3 {
		t.Fatal(calls, h.Context)
	}
}

func TestBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		decision Decision
		want     error
		uses     int
	}{
		{"unknown", Decision{Call: &Call{Name: "shell", Input: ""}}, ErrDenied, 0},
		{"denied input", Decision{Call: &Call{Name: "read", Input: "secret"}}, ErrDenied, 0},
		{"ambiguous", Decision{Answer: "ok", Call: &Call{Name: "read", Input: ""}}, ErrInvalid, 0},
		{"empty", Decision{}, ErrInvalid, 0},
		{"limit", Decision{Call: &Call{Name: "read", Input: ""}}, ErrLimit, 1},
		{"revoked", Decision{Call: &Call{Name: "read", Input: ""}}, ErrDenied, 1},
		{"cancel", Decision{Call: &Call{Name: "read", Input: ""}}, context.Canceled, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			uses := 0
			h := Harness{
				Model: func(context.Context, Request) (Decision, error) {
					if tc.name == "cancel" {
						cancel()
					}
					return tc.decision, nil
				},
				Tools:      Tools{"read": func(context.Context, string) (string, error) { uses++; return "data", nil }},
				Boundaries: Boundaries{MaxToolCalls: 1, Allow: func(c Call) bool { return c.Input != "secret" && uses == 0 }},
			}
			if tc.name == "revoked" {
				h.Boundaries.MaxToolCalls = 2
			}
			answer, err := h.Turn(ctx, "task")
			if !errors.Is(err, tc.want) || uses != tc.uses || answer != "" || len(h.Context) != 0 {
				t.Fatal(err, uses, h.Context)
			}
		})
	}
}

func TestFailureDoesNotCommitOrRetry(t *testing.T) {
	failed := errors.New("unavailable")
	for _, source := range []string{"tool", "model"} {
		t.Run(source, func(t *testing.T) {
			uses := 0
			h := Harness{
				Context:    Context{{Prompt: "prior", Answer: "answer"}},
				Boundaries: Boundaries{MaxToolCalls: 2},
				Model: func(_ context.Context, r Request) (Decision, error) {
					if len(r.Results) > 0 {
						return Decision{}, failed
					}
					return Decision{Call: &Call{Name: "read"}}, nil
				},
				Tools: Tools{"read": func(context.Context, string) (string, error) {
					uses++
					if source == "tool" {
						return "", failed
					}
					return "data", nil
				}},
			}
			if _, err := h.Turn(t.Context(), "task"); err != failed || uses != 1 || !reflect.DeepEqual(h.Context, Context{{Prompt: "prior", Answer: "answer"}}) {
				t.Fatal(err, uses, h.Context)
			}
		})
	}
}
