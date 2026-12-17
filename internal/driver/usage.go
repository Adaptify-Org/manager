package driver

import "encoding/json"

// Usage contains measurements only. The original task, prompts, model output,
// tool arguments and provider event stream must stay out of Process history.
// Satisfies: F2.8, F2.16.
type Usage struct {
	FramingBytes    *int      `json:"framing_bytes,omitempty"`
	AnswerBytes     *int      `json:"answer_bytes,omitempty"`
	MCP             *MCPUsage `json:"mcp,omitempty"`
	InvalidCounters bool      `json:"invalid_counters,omitempty"`

	HistorySavedBytes int  `json:"history_saved_bytes,omitempty"`
	HistoryBytes      int  `json:"history_bytes,omitempty"`
	InboxBytes        int  `json:"inbox_bytes,omitempty"`
	Repeated          bool `json:"repeated_prompt,omitempty"`

	PromptBytes int            `json:"prompt_bytes"`
	SystemBytes int            `json:"system_bytes"`
	SchemaBytes int            `json:"schema_bytes"`
	RoleBytes   int            `json:"role_bytes"`
	Attempts    int            `json:"attempts"`
	Tools       map[string]int `json:"tool_calls"`
	Tokens      *Tokens        `json:"tokens,omitempty"`
	CostUSD     *float64       `json:"estimated_cost_usd,omitempty"`
}

// MCPUsage measures what Manager served. A client decides which of those
// bytes to put in the model context. Discovery and results are separate.
type MCPUsage struct {
	InstructionsBytes *int `json:"instructions_bytes,omitempty"`
	DefinitionsBytes  *int `json:"definitions_bytes,omitempty"`
	ResultBytes       int  `json:"result_bytes"`
	Results           int  `json:"results"`
}

// Count the policy, separators and serialization overhead once per request.
func (u *Usage) frame(size int) {
	n := size - u.PromptBytes - u.InboxBytes - u.SystemBytes - u.SchemaBytes - u.RoleBytes - u.HistoryBytes
	if n >= 0 {
		u.FramingBytes = &n
	}
}

// Tokens normalizes input to include cache hits and writes. Reasoning is
// part of output. Missing fields are unknown, even when others are present.
type Tokens struct {
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  *int64 `json:"cache_read,omitempty"`
	CacheWrite *int64 `json:"cache_write,omitempty"`
	Reasoning  *int64 `json:"reasoning,omitempty"`
}

// Total returns only measured tokens. Input includes cache activity and
// output includes reasoning. A nil total means the measurement is missing.
func (u *Usage) Total() *int64 {
	if u == nil || u.Tokens == nil {
		return nil
	}
	n := u.Tokens.Input + u.Tokens.Output
	return &n
}

func (u *Usage) call(tool string) {
	if u.Tools == nil {
		u.Tools = make(map[string]int)
	}
	u.Tools["manager."+tool]++
}

// Docker Agent v1.171 emits one last_message per model call and may
// refresh the session snapshot separately. The cost is already cumulative.
// Cache buckets are disjoint from fresh input. Reasoning is part of output.
func (u *Usage) report(raw json.RawMessage) {
	var event struct {
		Cost     float64 `json:"cost"`
		Snapshot bool    `json:"snapshot_only"`
		Last     *struct {
			Input     *int64 `json:"input_tokens"`
			Output    *int64 `json:"output_tokens"`
			Read      *int64 `json:"cached_input_tokens"`
			Write     *int64 `json:"cached_write_tokens"`
			Reasoning *int64 `json:"reasoning_tokens"`
		} `json:"last_message"`
	}
	if json.Unmarshal(raw, &event) != nil {
		u.InvalidCounters = true
		u.Tokens = nil
		return
	}
	if event.Cost > 0 && event.Cost < 1e9 {
		u.CostUSD = &event.Cost
	}
	m := event.Last
	if event.Snapshot || m == nil || u.InvalidCounters {
		return
	}
	if u.Tools == nil {
		u.Tools = make(map[string]int)
	}
	for _, n := range []*int64{m.Input, m.Output, m.Read, m.Write, m.Reasoning} {
		if n != nil && (*n < 0 || *n > 1<<40) {
			u.InvalidCounters = true
		}
	}
	if u.InvalidCounters || m.Input == nil || m.Output == nil || m.Reasoning != nil && *m.Reasoning > *m.Output {
		u.InvalidCounters = true
		u.Tokens = nil
		return
	}
	if u.Tokens == nil {
		u.Tokens = &Tokens{CacheRead: new(int64), CacheWrite: new(int64), Reasoning: new(int64)}
	}
	t := u.Tokens
	t.Input += *m.Input
	t.Output += *m.Output
	add := func(total **int64, n *int64) {
		if n == nil {
			*total = nil
		} else if *total != nil {
			**total += *n
		}
	}
	add(&t.CacheRead, m.Read)
	add(&t.CacheWrite, m.Write)
	add(&t.Reasoning, m.Reasoning)
	if m.Read != nil {
		t.Input += *m.Read
	}
	if m.Write != nil {
		t.Input += *m.Write
	}
}
