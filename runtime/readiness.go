package runtime

import (
	"context"
	"time"

	"manager/internal/driver"
)

// Readiness describes admission at one instant. A local login check can
// neither reserve a task slot nor establish remaining subscription quota.
// Satisfies: F2.14.
type Readiness struct {
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
	Connection string `json:"connection,omitempty"`
}

// CheckTask checks the same slot and daily limits as a new task before
// asking the driver for the first approved, available profile.
func (r Registry) CheckTask(ctx context.Context, home, name string) Readiness {
	return r.CheckEngine(ctx, home, name, "")
}

func (r Registry) CheckEngine(ctx context.Context, home, name, engine string) Readiness {
	a, ok := r.Actors[name]
	if !ok {
		return Readiness{State: "blocked", Reason: "unknown_actor"}
	}
	if a.Agent.Driver == "mcp" {
		return Readiness{State: "external", Reason: "client_required"}
	}
	if _, available := r.nextSlot(name); !available {
		return Readiness{State: "busy", Reason: "actor_busy"}
	}
	if reason := r.limit(name, time.Now()); reason != "" {
		return Readiness{State: "blocked", Reason: reason}
	}
	var profile string
	var err error
	if engine == "" || engine == a.Agent.Driver {
		profile, err = driver.Probe(ctx, home, name, a)
	} else {
		profile, err = driver.ProbeEngine(ctx, home, name, a, engine)
	}
	if err != nil {
		return Readiness{State: "blocked", Reason: err.Error()}
	}
	state := "ready"
	if a.Agent.Driver == "cortexos" {
		// The socket and reader are configured. No review has been sent.
		state = "configured"
	}
	return Readiness{State: state, Connection: profile}
}
