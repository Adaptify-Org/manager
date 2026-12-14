package agent

import (
	"errors"
	"math"
	"time"
)

// Limits governs provider tasks. Team limits apply across Actors. An Actor
// may add a smaller daily budget or a shorter timeout for its own calls.
// Satisfies: F1.14.
type Limits struct {
	Tokens      *int64   `yaml:"tokens,omitempty" json:"tokens,omitempty"`
	Cost        *float64 `yaml:"cost,omitempty" json:"cost,omitempty"`
	Duration    string   `yaml:"duration,omitempty" json:"duration,omitempty"`
	Concurrency *int     `yaml:"concurrency,omitempty" json:"concurrency,omitempty"`
}

// Capacity is the number of simultaneous Processes this Actor can own.
// Resident workers and external clients always have one slot.
// Satisfies: F1.15.
func (a Actor) Capacity() int {
	if a.Limits != nil && a.Limits.Concurrency != nil {
		return *a.Limits.Concurrency
	}
	return 1
}

func (l *Limits) validate() error {
	if l == nil {
		return nil
	}
	if l.Tokens != nil && *l.Tokens <= 0 {
		return errors.New("limits.tokens must be positive")
	}
	if l.Cost != nil && (*l.Cost <= 0 || math.IsNaN(*l.Cost) || math.IsInf(*l.Cost, 0)) {
		return errors.New("limits.cost must be a positive USD amount")
	}
	if l.Concurrency != nil && *l.Concurrency <= 0 {
		return errors.New("limits.concurrency must be positive")
	}
	if l.Duration != "" && l.Duration != "unlimited" {
		d, err := time.ParseDuration(l.Duration)
		if err != nil || d <= 0 || d > 10*time.Minute {
			return errors.New("limits.duration must be unlimited or positive and at most 10m")
		}
	}
	return nil
}

// Timeout returns the shortest explicit deadline. Zero means the operator
// chose unlimited and no other layer imposed a finite limit.
// Satisfies: F1.14.
func (t Team) Timeout(name string) time.Duration {
	a := t.Actors[name]
	timeout := time.Duration(a.Agent.Timeout) * time.Second
	unlimited := false
	for _, limits := range []*Limits{t.Limits, a.Limits} {
		if limits != nil && limits.Duration == "unlimited" {
			unlimited = true
			continue
		}
		if limits != nil && limits.Duration != "" {
			d, _ := time.ParseDuration(limits.Duration)
			if timeout == 0 || d < timeout {
				timeout = d
			}
		}
	}
	if timeout == 0 && !unlimited {
		return 2 * time.Minute
	}
	return timeout
}
