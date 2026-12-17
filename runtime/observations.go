package runtime

import (
	"fmt"
	"sync/atomic"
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

// A command can outlast the remaining task even though it has its own
// deadline. Alert once per shell session. Admission precedes the driver timer,
// so remaining time is approximate, not a guarantee.
// Satisfies: S1.9.2.
type shellFeedback struct {
	started time.Time
	limit   time.Duration
	warned  atomic.Bool
}

func (m messenger) ShellFeedback() string {
	f := m.feedback
	if f == nil || f.limit == 0 {
		return ""
	}
	commandLimit := 20 * time.Second
	if m.DevelopmentShell() || m.ReviewShell() {
		commandLimit = 90 * time.Second
	}
	left := f.limit - time.Since(f.started)
	if left >= commandLimit || f.warned.Swap(true) {
		return ""
	}
	if left < time.Second {
		return "[Manager: task deadline imminent]"
	}
	return fmt.Sprintf("[Manager: about %s left for this task]", left.Round(time.Second))
}
