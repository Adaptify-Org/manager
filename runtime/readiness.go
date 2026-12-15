package runtime

import (
	"context"
	"time"

	"manager/internal/driver"
)

// Readiness describes admission at one instant. A local engine check can
// neither reserve a task slot nor establish remaining subscription quota.
// Satisfies: F2.14.
type Readiness struct {
	State      string        `json:"state"`
	Reason     string        `json:"reason,omitempty"`
	Cause      *driver.Cause `json:"cause,omitempty"`
	Connection string        `json:"connection,omitempty"`
}

// ReadyLocally checks the saved policy and limits without probing a provider.
func (r Registry) ReadyLocally(home, name string) bool {
	return r.limit(name, time.Now()) == "" && driver.Permits(home, name, r.Actors[name])
}

// CheckTask checks the same slot and daily limits as a new task before
// asking the driver for the approved profile.
func (r Registry) CheckTask(ctx context.Context, home, name string) Readiness {
	return r.CheckProvider(ctx, home, name, "")
}

// CheckProvider runs the checks of CheckTask with the engine of the named
// provider's own account, or the default's for none.
func (r Registry) CheckProvider(ctx context.Context, home, name, engine string) Readiness {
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
	if p := r.worker(name); p != nil && p.Resident() {
		if p.Status == "starting" {
			return Readiness{State: "blocked", Reason: "agent_starting"}
		}
		if err := (&Host{home: home}).checkAgent(*p); err != nil {
			return Readiness{State: "blocked", Reason: err.Error()}
		}
	}
	profile, err := driver.Probe(ctx, home, name, a, engine)
	if err != nil {
		return Readiness{State: "blocked", Reason: err.Error(), Cause: driver.CauseOf(err)}
	}
	state := "ready"
	if a.Agent.Driver == "cortexos" {
		// The socket and reader are configured. No review has been sent.
		state = "configured"
	}
	return Readiness{State: state, Connection: profile}
}
