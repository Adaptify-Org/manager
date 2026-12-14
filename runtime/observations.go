package runtime

import (
	"sync"
	"time"

	"manager/internal/driver"
	"manager/internal/services"
)

// An MCP subprocess can outlive a slot. Only its original Process can
// receive its observations. Telemetry failures must not retry a tool.
// Satisfies: F2.16, F2.17.
func (m messenger) observe(o services.Observation) {
	_ = m.host.locked(func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p == nil || p.Status != "running" || p.Usage == nil {
			return nil
		}
		u := p.Usage
		if u.MCP == nil {
			u.MCP = &driver.MCPUsage{}
		}
		switch {
		case o.Tool != "":
			if u.Tools == nil {
				u.Tools = make(map[string]int)
			}
			u.Tools[o.Tool]++
		case o.Instructions != nil:
			u.MCP.InstructionsBytes = o.Instructions
		case o.Definitions != nil:
			u.MCP.DefinitionsBytes = o.Definitions
		case o.Result != nil:
			u.MCP.ResultBytes += *o.Result
			u.MCP.Results++
		}
		return m.host.save(r)
	})
}

// meter keeps the provider's running counts and the task's deadline on a
// running Process. One writer holds only the latest values, so the task
// never waits on the registry. A failed write is dropped: the next reading
// or the final record carries it.
// Satisfies: F2.17.
type meter struct {
	mu       sync.Mutex
	usage    *driver.Usage
	deadline *time.Time
	ready    chan struct{}
}

func (m *meter) Usage(u driver.Usage)  { m.set(func() { m.usage = &u }) }
func (m *meter) Deadline(at time.Time) { m.set(func() { m.deadline = &at }) }

func (m *meter) set(change func()) {
	m.mu.Lock()
	change()
	m.mu.Unlock()
	select {
	case m.ready <- struct{}{}:
	default:
	}
}

func (h *Host) meter(name, id string) (*meter, func()) {
	m := &meter{ready: make(chan struct{}, 1)}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-m.ready:
			}
			m.mu.Lock()
			u, at := m.usage, m.deadline
			m.mu.Unlock()
			_ = h.locked(func(r *Registry) error {
				p := r.live(name, id)
				if p == nil || p.Status != "running" {
					return nil
				}
				changed := u != nil && advance(p.Usage, *u)
				if at != nil && (p.Deadline == nil || !p.Deadline.Equal(*at)) {
					p.Deadline, changed = at, true
				}
				if !changed {
					return nil
				}
				return h.save(r)
			})
		}
	}()
	return m, func() { close(done); <-stopped }
}

// Only a later model call, or counters that just broke, replace a reading.
// Tool and MCP counts stay with the MCP server, which records them on the
// same Process. The final write replaces the whole record.
func advance(stored *driver.Usage, m driver.Usage) bool {
	if stored == nil || m.ModelCalls < stored.ModelCalls ||
		m.ModelCalls == stored.ModelCalls && (!m.InvalidCounters || stored.InvalidCounters) {
		return false
	}
	stored.ModelCalls, stored.Tokens, stored.InvalidCounters, stored.CostUSD = m.ModelCalls, m.Tokens, m.InvalidCounters, m.CostUSD
	stored.ContextTokens, stored.ContextLimit, stored.Partial = m.ContextTokens, m.ContextLimit, true
	return true
}

// The validated provider transcript and the MCP server describe the same
// calls. Retain the larger count per tool, even after a truncated stream.
func mergeObservations(final, observed *driver.Usage) {
	if final == nil || observed == nil {
		return
	}
	final.MCP = observed.MCP
	for tool, n := range observed.Tools {
		if final.Tools == nil {
			final.Tools = make(map[string]int)
		}
		final.Tools[tool] = max(n, final.Tools[tool])
	}
}
