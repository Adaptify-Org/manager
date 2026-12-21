package driver

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Optional measurements cannot turn a valid answer into a failure. A
// measured zero differs from missing or inconsistent telemetry.
// Verifies: F2.8, F2.16.
func TestUsageCounters(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"input_tokens":10}`,
		`{"input_tokens":10,"output_tokens":-1}`,
		`{"input_tokens":10,"output_tokens":1,"cached_input_tokens":-1}`,
		`{"input_tokens":10,"output_tokens":1,"reasoning_tokens":2}`,
		`{"input_tokens":"private","output_tokens":2}`,
	} {
		var u Usage
		u.report(json.RawMessage(`{"cost":-1,"last_message":` + raw + `}`))
		if u.Tokens != nil || u.CostUSD != nil || !u.InvalidCounters {
			t.Fatal(raw)
		}
	}
	var u Usage
	u.report(json.RawMessage(`{"cost":0,"last_message":{"input_tokens":0,"output_tokens":0}}`))
	if u.Tokens == nil || *u.Total() != 0 || u.CostUSD != nil {
		t.Fatal(u)
	}
}

// Every reported model call counts, even when its counters are unusable.
// Context readings are the latest values. Zero or absent readings are
// unknown. A copy for the meter does not move with later events.
// Verifies: F2.17.
func TestUsageMeter(t *testing.T) {
	var u Usage
	first := u.report(json.RawMessage(`{"context_length":15,"context_limit":1000,"cost":0.001,"last_message":{"input_tokens":10,"cached_input_tokens":0,"output_tokens":5}}`))
	m := u.meter()
	snapshot := u.report(json.RawMessage(`{"snapshot_only":true,"context_length":20,"context_limit":0,"cost":0.002}`))
	if !first || snapshot || u.ModelCalls != 1 || *u.ContextTokens != 20 || u.ContextLimit != nil || *u.CostUSD != 0.002 {
		t.Fatal(u)
	}
	later := u.report(json.RawMessage(`{"last_message":{"input_tokens":1,"cached_input_tokens":4,"output_tokens":1}}`))
	invalid := u.report(json.RawMessage(`{"last_message":{"input_tokens":-1,"output_tokens":1}}`))
	broken := u.report(json.RawMessage(`{"last_message":"private"}`))
	if !later || !invalid || !broken || u.ModelCalls != 3 || u.Tokens != nil || !u.InvalidCounters || u.ContextTokens != nil {
		t.Fatal(u)
	}
	if m.ModelCalls != 1 || m.Tokens.Input != 10 || *m.Tokens.CacheRead != 0 || *m.ContextTokens != 15 ||
		*m.ContextLimit != 1000 || *m.CostUSD != 0.001 || m.InvalidCounters {
		t.Fatal(m)
	}
	var fresh Usage
	if !fresh.report(json.RawMessage(`"private"`)) || !fresh.InvalidCounters || fresh.ModelCalls != 0 {
		t.Fatal("a broken event did not reach the meter", fresh)
	}
}

type deadlineMeter struct{ at time.Time }

func (m *deadlineMeter) Deadline(at time.Time) { m.at = at }
func (m *deadlineMeter) Usage(Usage)           {}

// The recorded deadline is the one the task's own timer enforces, set when
// the provider run starts rather than when the Process was reserved.
// Verifies: F2.17.
func TestRunDeadline(t *testing.T) {
	m := &deadlineMeter{}
	var timer time.Time
	task := &Task{timeout: time.Minute, Meter: m, run: func(ctx context.Context, _ *os.File) (json.RawMessage, error) {
		timer, _ = ctx.Deadline()
		return json.RawMessage(`"ok"`), nil
	}}
	before := time.Now()
	if _, err := task.Run(context.Background(), nil); err != nil || !m.at.Equal(timer) || m.at.Before(before.Add(time.Minute)) {
		t.Fatal(m.at, timer, err)
	}
}

// Verifies: F2.8.
func TestEngineUsage(t *testing.T) {
	var u Usage
	u.report(json.RawMessage(`{"last_message":{"input_tokens":1,"cached_input_tokens":2,"cached_write_tokens":3,"output_tokens":4},"cost":0.001}`))
	u.report(json.RawMessage(`{"snapshot_only":true,"input_tokens":6,"output_tokens":4,"cost":0.001}`))
	u.report(json.RawMessage(`{"last_message":{"input_tokens":5,"cached_input_tokens":4,"cached_write_tokens":0,"output_tokens":2},"cost":0.003}`))
	if u.Tokens == nil || u.Tokens.Input != 15 || u.Tokens.Output != 6 || *u.Tokens.CacheRead != 6 ||
		*u.Tokens.CacheWrite != 3 || u.CostUSD == nil || *u.CostUSD != 0.003 {
		t.Fatal(u)
	}
}
