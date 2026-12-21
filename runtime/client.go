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
	p, lease, err := h.beginClient(name, "mcp", nil)
	if err != nil {
		return err
	}
	defer lease.Close()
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
	mu.Lock()
	defer mu.Unlock()
	saveErr := h.finishClient(name, p.ID, err != nil && ctx.Err() == nil, calls)
	if saveErr != nil {
		return saveErr
	}
	return err
}

func (h *Host) beginClient(name, kind string, prepare func(*Registry, *Process) error) (Process, *os.File, error) {
	var lease *os.File
	var p Process
	err := h.locked(func(r *Registry) error {
		if r.Actors[name].Agent.Driver != kind || r.Live(name) != nil {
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
		if prepare != nil {
			if err := prepare(r, &p); err != nil {
				return err
			}
		}
		r.Processes = append(r.Processes, p)
		return h.save(r)
	})
	if err != nil && lease != nil {
		lease.Close()
	}
	return p, lease, err
}

func (h *Host) finishClient(name, id string, failed bool, calls map[string]int) error {
	return h.locked(func(r *Registry) error {
		current := r.Live(name)
		if current == nil || current.ID != id {
			return unavailable
		}
		if calls != nil {
			current.Usage.Tools = maps.Clone(calls)
		}
		if current.Definition.Agent.Driver == "harness" {
			r.stopExchange(current)
		}
		if !failed {
			current.finish("stopped")
		} else {
			current.Failure = "client_failed"
			current.finish("failed")
		}
		return h.save(r)
	})
}
