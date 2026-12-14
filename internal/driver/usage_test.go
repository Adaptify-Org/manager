package driver

import (
	"encoding/json"
	"testing"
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
