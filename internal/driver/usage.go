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
	MemoryBytes  int  `json:"memory_bytes,omitempty"`
	Repeated     bool `json:"repeated_prompt,omitempty"`

	PromptBytes int            `json:"prompt_bytes"`
	SystemBytes int            `json:"system_bytes"`
	SchemaBytes int            `json:"schema_bytes"`
	RoleBytes   int            `json:"role_bytes"`
	Attempts    int            `json:"attempts"`
	Tools       map[string]int `json:"tool_calls"`
	Tokens      *Tokens        `json:"tokens,omitempty"`
	CostUSD     *float64       `json:"estimated_cost_usd,omitempty"`

	// ModelCalls counts reported model calls, even with invalid counters.
	// The context size and limit are the provider's latest readings.
	// Partial marks a reading written while the task ran. The final write
	// replaces it, so a task that ended without one has no final counts. A
	// Claude CLI run that ends before the CLI's own total keeps it too.
	ModelCalls    int    `json:"model_calls,omitempty"`
	ContextTokens *int64 `json:"context_tokens,omitempty"`
	ContextLimit  *int64 `json:"context_limit,omitempty"`
	Partial       bool   `json:"partial,omitempty"`

	// ModelRuns counts the engine runs of a task that called continue,
	// from 2, each once it starts. Tokens, cost, calls, tools and the bytes
	// sent add up across them, and the context is the current run's. The
	// engine counts cost per run.
	ModelRuns int `json:"model_runs,omitempty"`
	spent     float64
	earlier   sent
}

// sent counts the bytes of the requests before the current run.
type sent struct{ prompt, system, schema, role, history, inbox, memory, framing int }

func (b sent) parts() int {
	return b.prompt + b.system + b.schema + b.role + b.history + b.inbox + b.memory
}

func (u *Usage) sent() sent {
	b := sent{u.PromptBytes, u.SystemBytes, u.SchemaBytes, u.RoleBytes, u.HistoryBytes, u.InboxBytes, u.MemoryBytes, 0}
	if u.FramingBytes != nil {
		b.framing = *u.FramingBytes
	}
	return b
}

// rerun starts a fresh engine run of the same task. It carries the same
// request again without the inbox, so the bytes count every run.
func (u *Usage) rerun() {
	if u.CostUSD != nil {
		u.spent = *u.CostUSD
	}
	u.ContextTokens = nil
	total, before := u.sent(), u.earlier
	u.earlier = total
	u.PromptBytes += total.prompt - before.prompt
	u.SystemBytes += total.system - before.system
	u.SchemaBytes += total.schema - before.schema
	u.RoleBytes += total.role - before.role
	u.HistoryBytes += total.history - before.history
}

// notes counts the notes the current run starts on.
func (u *Usage) notes(size int) { u.MemoryBytes = u.earlier.memory + size }

// MCPUsage measures what Manager served. A client decides which of those
// bytes to put in the model context. Discovery and results are separate.
type MCPUsage struct {
	InstructionsBytes *int `json:"instructions_bytes,omitempty"`
	DefinitionsBytes  *int `json:"definitions_bytes,omitempty"`
	ResultBytes       int  `json:"result_bytes"`
	Results           int  `json:"results"`
}

// Count the policy, separators and serialization overhead once per request,
// from the current run's parts, on top of the runs before it.
func (u *Usage) frame(size int) {
	n := size - (u.sent().parts() - u.earlier.parts())
	if n >= 0 {
		n += u.earlier.framing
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

// clone copies tokens that a run's model calls go on adding to.
func (t *Tokens) clone() *Tokens {
	if t == nil {
		return nil
	}
	c := *t
	for _, n := range []**int64{&c.CacheRead, &c.CacheWrite, &c.Reasoning} {
		if *n != nil {
			v := **n
			*n = &v
		}
	}
	return &c
}

// plus adds a run's own tokens to those of the earlier runs, as a new
// value. A part either leaves unknown stays unknown.
func (t *Tokens) plus(run *Tokens) *Tokens {
	if t == nil || run == nil {
		return run
	}
	add := func(a, b *int64) *int64 {
		if a == nil || b == nil {
			return nil
		}
		n := *a + *b
		return &n
	}
	return &Tokens{t.Input + run.Input, t.Output + run.Output, add(t.CacheRead, run.CacheRead), add(t.CacheWrite, run.CacheWrite), add(t.Reasoning, run.Reasoning)}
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
// Report whether a meter should see it: a counted model call or an event
// that broke the counters.
func (u *Usage) report(raw json.RawMessage) bool {
	var event struct {
		Cost     float64 `json:"cost"`
		Snapshot bool    `json:"snapshot_only"`
		Length   *int64  `json:"context_length"`
		Limit    *int64  `json:"context_limit"`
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
		u.Tokens, u.ContextTokens, u.ContextLimit = nil, nil, nil
		return true
	}
	if event.Cost > 0 && event.Cost < 1e9 {
		cost := u.spent + event.Cost
		u.CostUSD = &cost
	}
	u.ContextTokens, u.ContextLimit = reading(event.Length), reading(event.Limit)
	m := event.Last
	if event.Snapshot || m == nil {
		return false
	}
	u.ModelCalls++
	if u.InvalidCounters {
		return true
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
		return true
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
	return true
}

// A zero, negative or implausible reading is unknown, never a measurement.
func reading(n *int64) *int64 {
	if n == nil || *n <= 0 || *n > 1<<40 {
		return nil
	}
	return n
}

// meter copies the running measurements for a slower reader. The stream
// keeps adding to the token counters, so they are copied, never shared.
func (u *Usage) meter() Usage {
	m := Usage{ModelCalls: u.ModelCalls, InvalidCounters: u.InvalidCounters, CostUSD: u.CostUSD,
		ContextTokens: u.ContextTokens, ContextLimit: u.ContextLimit}
	if u.Tokens != nil {
		t := *u.Tokens
		for _, n := range []**int64{&t.CacheRead, &t.CacheWrite, &t.Reasoning} {
			if *n != nil {
				v := **n
				*n = &v
			}
		}
		m.Tokens = &t
	}
	return m
}
