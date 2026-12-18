// Satisfies: S2.7.6.
package direct

import (
	"context"
	"time"
)

// SignInPause belongs to exactly one failed provider attempt. No tokens,
// account details or provider-supplied error text enter the terminal event.
type SignInPause struct {
	Status       int
	InvalidGrant bool
	retry        chan struct{}
}

// Retry never blocks the UI. Each retry requires a fresh operator action.
func (p *SignInPause) Retry() {
	select {
	case p.retry <- struct{}{}:
	default:
	}
}

func (c *conversation) waitForSignIn(ctx context.Context, status int, invalidGrant bool) bool {
	if ctx.Err() != nil {
		return false
	}
	p := &SignInPause{Status: status, InvalidGrant: invalidGrant, retry: make(chan struct{}, 1)}
	c.report(Update{SignIn: p})
	timer := time.NewTimer(10 * time.Minute)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	case <-p.retry:
		return ctx.Err() == nil
	}
}
