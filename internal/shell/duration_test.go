package shell

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Verifies: F1.14.
func TestCommandLifetime(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	for _, unlimited := range []bool{false, true} {
		ctx, cancel := NewSession(unlimited).commandContext(parent, 90*time.Second)
		if _, ok := ctx.Deadline(); ok == unlimited {
			t.Errorf("wrong deadline with unlimited=%v", unlimited)
		}
		if unlimited {
			stop()
			if ctx.Err() != context.Canceled {
				t.Error("lost operator cancellation")
			}
		}
		cancel()
	}
}

// A command takes the time the model asked for, whether or not the task
// has a duration limit, and the stop note names that time and how to ask
// for more. The task's own end still ends it.
// Verifies: F1.14, F1.19, F1.21.
func TestCommandTime(t *testing.T) {
	for _, unlimited := range []bool{false, true} {
		s := NewSession(unlimited)
		s.call = Call{Wait: 3 * time.Hour}
		ctx, cancel := s.commandContext(t.Context(), developDeadline)
		at, ok := ctx.Deadline()
		if !ok || time.Until(at) < 2*time.Hour || s.deadline(developDeadline) != 3*time.Hour {
			t.Errorf("ignored the time asked for with unlimited=%v", unlimited)
		}
		cancel()
	}
	parent, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	s := NewSession(false)
	s.call = Call{Wait: time.Hour}
	ctx, cancel := s.commandContext(parent, developDeadline)
	defer cancel()
	if at, ok := ctx.Deadline(); !ok || time.Until(at) > time.Minute {
		t.Error("a command outlived its task")
	}
	expired, done := context.WithTimeout(t.Context(), time.Nanosecond)
	defer done()
	<-expired.Done()
	got, ok := (&output{keep: true}).result(nil, expired, t.Context(), -1, s.deadline(developDeadline))
	if !ok || !strings.Contains(got, "at its 3600-second deadline") || !strings.Contains(got, "timeout_seconds") {
		t.Fatal(got)
	}
	// A negative time is refused before anything runs.
	if _, err := s.Call(t.Context(), Config{}, "exit 0", Call{Wait: -time.Second}); err == nil || !strings.Contains(err.Error(), "timeout_seconds") {
		t.Fatal(err)
	}
}
