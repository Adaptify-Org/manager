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

	HistoryBytes int  `json:"history_bytes,omitempty"`
	InboxBytes   int  `json:"inbox_bytes,omitempty"`
	Repeated     bool `json:"repeated_prompt,omitempty"`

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
// Retries replace this view. The attempts counter tracks repeated dispatches.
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

// Decode counters separately so bad or missing telemetry cannot change an
// answer or a fallback decision. Only read the cumulative terminal event.
func (u *Usage) report(provider string, usage, cost json.RawMessage) {
	if u.Tools == nil {
		u.Tools = make(map[string]int)
	}
	var usd *float64
	if json.Unmarshal(cost, &usd) == nil && usd != nil && *usd >= 0 && *usd < 1e9 {
		u.CostUSD = usd
	}
	if len(usage) == 0 || string(usage) == "null" {
		return
	}
	u.InvalidCounters = true
	var v struct {
		Input     *int64 `json:"input_tokens"`
		Output    *int64 `json:"output_tokens"`
		Cached    *int64 `json:"cached_input_tokens"`
		Read      *int64 `json:"cache_read_input_tokens"`
		Write     *int64 `json:"cache_creation_input_tokens"`
		Reasoning *int64 `json:"reasoning_output_tokens"`
	}
	if json.Unmarshal(usage, &v) != nil || v.Input == nil || v.Output == nil {
		return
	}
	for _, n := range []*int64{v.Input, v.Output, v.Cached, v.Read, v.Write, v.Reasoning} {
		if n != nil && (*n < 0 || *n > 1<<40) {
			return
		}
	}
	t := Tokens{Input: *v.Input, Output: *v.Output, Reasoning: v.Reasoning}
	if provider == "claude" {
		t.CacheRead, t.CacheWrite = v.Read, v.Write
		if v.Read != nil {
			t.Input += *v.Read
		}
		if v.Write != nil {
			t.Input += *v.Write
		}
	} else {
		t.CacheRead = v.Cached
	}
	if (t.CacheRead != nil && *t.CacheRead > t.Input) || (t.Reasoning != nil && *t.Reasoning > t.Output) {
		return
	}
	u.InvalidCounters = false
	u.Tokens = &t
}
