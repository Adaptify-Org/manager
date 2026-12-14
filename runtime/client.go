package runtime

import (
	"context"
	"crypto/rand"
	"maps"
	"os"
	"sync"

	"manager/internal/driver"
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
		p.Usage = &driver.Usage{Tools: make(map[string]int)}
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
	var mu sync.Mutex
	calls := map[string]int{}
	m := messenger{host: h, name: name, id: p.ID}
	err = services.Serve(ctx, m, p.Access.MCP["manager"], func(o services.Observation) {
		if o.Tool != "" {
			mu.Lock()
			calls[o.Tool]++
			mu.Unlock()
		}
		m.observe(o)
	}, nil)
	saveErr := h.locked(func(r *Registry) error {
		current := r.Live(name)
		if current == nil || current.ID != p.ID {
			return unavailable
		}
		mu.Lock()
		current.Usage.Tools = maps.Clone(calls)
		mu.Unlock()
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
