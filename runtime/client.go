package runtime

import (
	"context"
	"crypto/rand"
	"os"

	"manager/internal/services"
)

// An external MCP client owns the foreground Process for its entire
// connection. No model executable or login is needed for this Actor.
// Satisfies: F1.12.
func (h *Host) attach(ctx context.Context, name string) error {
	var lease *os.File
	var p Process
	err := h.locked(func(r *Registry) error {
		if r.Actors[name].Agent.Driver != "mcp" || r.Live(name) != nil {
			return unavailable
		}
		p = r.newProcess(name)
		if len(p.Access.MCP["manager"]) == 0 {
			return unavailable
		}
		var err error
		lease, err = h.lease(name)
		if err != nil || lease == nil {
			return unavailable
		}
		p.Status, p.RequestID = "running", "client-"+rand.Text()
		r.Processes = append(r.Processes, p)
		return h.save(r)
	})
	if lease != nil {
		defer lease.Close()
	}
	if err != nil {
		return err
	}
	err = services.Serve(ctx, messenger{h, name, p.ID}, p.Access.MCP["manager"])
	saveErr := h.locked(func(r *Registry) error {
		current := r.Live(name)
		if current == nil || current.ID != p.ID {
			return unavailable
		}
		if err == nil || ctx.Err() != nil {
			current.finish("stopped")
		} else {
			current.Failure = "client_failed"
			current.finish("failed")
		}
		return h.save(r)
	})
	if saveErr != nil {
		return saveErr
	}
	return err
}
