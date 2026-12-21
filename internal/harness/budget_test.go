package harness

import (
	"context"
	"errors"
	"reflect"

	"testing"
)

func TestZeroToolBudget(t *testing.T) {
	uses := 0
	h := Harness{
		Tools: Tools{"read": func(context.Context, string) (string, error) {
			uses++
			return "data", nil
		}},
	}
	h.Model = func(_ context.Context, req Request) (Decision, error) {
		if len(req.Tools) != 0 {
			t.Errorf("zero-budget request advertised tools: %v", req.Tools)
		}
		return Decision{Answer: "plain answer"}, nil
	}
	answer, err := h.Turn(t.Context(), "question")
	if err != nil || answer != "plain answer" || uses != 0 {
		t.Fatalf("Turn = (%q, %v), tool uses = %d", answer, err, uses)
	}
	if !reflect.DeepEqual(h.Context, Context{{Prompt: "question", Answer: "plain answer"}}) {
		t.Fatalf("context = %#v", h.Context)
	}
}

func TestZeroToolBudgetRejectsCallWithoutCommit(t *testing.T) {
	uses := 0
	h := Harness{
		Context: Context{{Prompt: "prior", Answer: "kept"}},
		Tools: Tools{"read": func(context.Context, string) (string, error) {
			uses++
			return "data", nil
		}},
		Model: func(_ context.Context, req Request) (Decision, error) {
			if len(req.Tools) != 0 {
				t.Errorf("zero-budget request advertised tools: %v", req.Tools)
			}
			return Decision{Call: &Call{Name: "read"}}, nil
		},
	}
	answer, err := h.Turn(t.Context(), "question")
	if answer != "" || !errors.Is(err, ErrLimit) || uses != 0 {
		t.Fatalf("Turn = (%q, %v), tool uses = %d", answer, err, uses)
	}
	if !reflect.DeepEqual(h.Context, Context{{Prompt: "prior", Answer: "kept"}}) {
		t.Fatalf("failed turn changed context: %#v", h.Context)
	}
}
