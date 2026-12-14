package shell

import (
	"context"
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
