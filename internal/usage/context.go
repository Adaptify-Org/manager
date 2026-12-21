package usage

import (
	"cmp"
	"slices"
	"time"
)

// ContextSize measures visible bytes once. RoughTokens is a size comparison
// only. Model-specific tokenization, replay and hidden provider instructions
// are outside Manager's view. Only measured tokens count toward budgets.
// Satisfies: F2.16.
type ContextSize struct {
	Bytes       int `json:"bytes"`
	RoughTokens int `json:"rough_tokens"`
}

// Component identifies the source of a recorded size without the payload.
type Component struct {
	Part string `json:"part"`
	ContextSize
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
		if r.ElapsedMS != nil {
			r.TokenStatus = "partial"
		}
		t := u.Tokens
		r.Tokens = u.Total()
		if t.CacheRead != nil {
			other := t.Input - *t.CacheRead
			r.NonCached = &other
		}
	case r.Driver == "mcp" || r.Driver == "cortexos" || r.Driver == "echo":
		r.TokenStatus = "unavailable"
	case u != nil && u.InvalidCounters:
		r.TokenStatus = "invalid"
	case r.ElapsedMS != nil:
		r.TokenStatus = "pending"
	case u == nil:
		r.TokenStatus = "no_record"
	default:
		r.TokenStatus = "missing"
	}
	if u == nil {
		return
	}
	part := func(name string, n int) {
		size := ContextSize{Bytes: n, RoughTokens: (n + 3) / 4}
		r.Context = append(r.Context, Component{Part: name, ContextSize: size})
		if r.ContextTotal == nil {
			r.ContextTotal = &ContextSize{}
		}
		r.ContextTotal.Bytes += size.Bytes
		r.ContextTotal.RoughTokens += size.RoughTokens
	}
	if r.Driver != "mcp" {
		part("prompt", u.PromptBytes)
		if u.InboxBytes > 0 {
			part("inbox", u.InboxBytes)
		}
		if u.MemoryBytes > 0 {
			part("memory", u.MemoryBytes)
		}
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
