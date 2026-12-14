package runtime

import (
	"sync"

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

// meter keeps the provider's running counts on a running Process. One
// writer holds only the latest reading, so the event stream never waits on
// the registry. A failed write is dropped: the final record carries all.
// Satisfies: F2.17.
func (h *Host) meter(name, id string) (record func(driver.Usage), stop func()) {
	var mu sync.Mutex
	var latest driver.Usage
	ready, done, stopped := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-ready:
			}
			mu.Lock()
			m := latest
			mu.Unlock()
			_ = h.locked(func(r *Registry) error {
				p := r.live(name, id)
				if p == nil || p.Status != "running" || !advance(p.Usage, m) {
					return nil
				}
				return h.save(r)
			})
		}
	}()
	record = func(u driver.Usage) {
		mu.Lock()
		latest = u
		mu.Unlock()
		select {
		case ready <- struct{}{}:
		default:
		}
	}
	return record, func() { close(done); <-stopped }
}

// Only a later model call replaces a reading. Tool and MCP counts stay
// with the MCP server, which records them on the same Process.
func advance(stored *driver.Usage, m driver.Usage) bool {
	if stored == nil || m.ModelCalls <= stored.ModelCalls {
		return false
	}
	stored.ModelCalls, stored.Tokens, stored.InvalidCounters, stored.CostUSD = m.ModelCalls, m.Tokens, m.InvalidCounters, m.CostUSD
	stored.ContextTokens, stored.ContextLimit = m.ContextTokens, m.ContextLimit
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
