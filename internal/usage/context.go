package usage

import (
	"cmp"
	"slices"
	"time"
)

// Component measures visible bytes once. RoughTokens is a size comparison
// only. Model-specific tokenization, replay and hidden provider instructions
// are outside Manager's view. Never use estimates in totals or limits.
// Satisfies: F2.16.
type Component struct {
	Part        string `json:"part"`
	Bytes       int    `json:"bytes"`
	RoughTokens int    `json:"rough_tokens"`
}

func (r *Run) account() {
	u := r.Usage
	if r.Status == "running" || r.Status == "starting" {
		ms := max(int64(0), time.Since(r.Started).Milliseconds())
		r.ElapsedMS = &ms
	}
	switch {
	case u != nil && u.Tokens != nil:
		r.TokenStatus = "reported"
		t := u.Tokens
		r.Tokens = u.Total()
		if t.CacheRead != nil {
			other := t.Input - *t.CacheRead
			r.NonCached = &other
		}
	case r.Driver == "mcp" || r.Driver == "cortexos" || r.Driver == "echo":
		r.TokenStatus = "unavailable"
	case r.ElapsedMS != nil:
		r.TokenStatus = "pending"
	case u == nil:
		r.TokenStatus = "no_record"
	case u.InvalidCounters:
		r.TokenStatus = "invalid"
	default:
		r.TokenStatus = "missing"
	}
	if u == nil {
		return
	}
	part := func(name string, n int) {
		r.Context = append(r.Context, Component{Part: name, Bytes: n, RoughTokens: (n + 3) / 4})
	}
	if r.Driver != "mcp" {
		part("prompt", u.PromptBytes)
		part("system", u.SystemBytes)
		part("role", u.RoleBytes)
		part("schema", u.SchemaBytes)
		part("history", u.HistoryBytes)
		if u.FramingBytes != nil {
			part("framing", *u.FramingBytes)
		}
	}
	if m := u.MCP; m != nil {
		if m.InstructionsBytes != nil {
			part("mcp_instructions", *m.InstructionsBytes)
		}
		if m.DefinitionsBytes != nil {
			part("mcp_definitions", *m.DefinitionsBytes)
		}
		if m.Results > 0 {
			part("tool_results", m.ResultBytes)
		}
	}
	slices.SortStableFunc(r.Context, func(a, b Component) int {
		return cmp.Compare(b.Bytes, a.Bytes)
	})
}
