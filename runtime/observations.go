package runtime

import (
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
