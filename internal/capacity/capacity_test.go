package capacity

import (
	"math"
	"testing"
	"time"
)

func TestEvaluate(t *testing.T) {
	now := time.Now()
	ok := Sample{At: now, TotalBytes: 16 << 30, AvailBytes: 8 << 30, Load1: 1, CPUs: 8, Pressure: PressureNormal}
	mod := func(f func(*Sample)) Sample { s := ok; f(&s); return s }
	cases := []struct {
		name string
		s    Sample
		want string
	}{
		{"admit", ok, ""},
		{"zero", Sample{}, "capacity: stale sample"},
		{"old", mod(func(s *Sample) { s.At = now.Add(-MaxSampleAge - time.Millisecond) }), "capacity: stale sample"},
		{"future", mod(func(s *Sample) { s.At = now.Add(time.Second) }), "capacity: stale sample"},
		{"no total", mod(func(s *Sample) { s.TotalBytes = 0 }), "capacity: malformed sample"},
		{"avail>total", mod(func(s *Sample) { s.AvailBytes = s.TotalBytes + 1 }), "capacity: malformed sample"},
		{"no cpus", mod(func(s *Sample) { s.CPUs = 0 }), "capacity: malformed sample"},
		{"nan load", mod(func(s *Sample) { s.Load1 = math.NaN() }), "capacity: malformed sample"},
		{"inf load", mod(func(s *Sample) { s.Load1 = math.Inf(1) }), "capacity: malformed sample"},
		{"neg load", mod(func(s *Sample) { s.Load1 = -1 }), "capacity: malformed sample"},
		{"pressure unknown", mod(func(s *Sample) { s.Pressure = PressureUnknown }), "capacity: memory pressure"},
		{"pressure warn", mod(func(s *Sample) { s.Pressure = PressureWarn }), "capacity: memory pressure"},
		{"pressure critical", mod(func(s *Sample) { s.Pressure = PressureCritical }), "capacity: memory pressure"},
		{"low pct", mod(func(s *Sample) { s.AvailBytes = s.TotalBytes/5 - 1 }), "capacity: low memory"},
		{"edge pct", mod(func(s *Sample) { s.TotalBytes, s.AvailBytes = 100<<30, 20<<30 }), ""},
		{"low abs", mod(func(s *Sample) { s.TotalBytes, s.AvailBytes = 2<<30, 1<<30-1 }), "capacity: low memory"},
		{"high load", mod(func(s *Sample) { s.Load1 = 6.01 }), "capacity: high load"},
		{"edge load", mod(func(s *Sample) { s.Load1 = 6 }), ""},
	}
	for _, c := range cases {
		if got := Evaluate(c.s, now); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestAcquireInvalidLimit(t *testing.T) {
	for _, n := range []int{0, -1, MaxLimit + 1} {
		if r, reason := Acquire(t.TempDir(), n); r != nil || reason != "capacity: invalid limit" {
			t.Errorf("limit %d: got %v %q", n, r != nil, reason)
		}
	}
}

// TestSample logs a real host sample; it asserts nothing about availability.
func TestSample(t *testing.T) {
	s, err := probe()
	if err != nil {
		t.Log("probe unavailable")
		return
	}
	t.Logf("total=%d avail=%d load1=%.2f cpus=%d pressure=%d", s.TotalBytes, s.AvailBytes, s.Load1, s.CPUs, s.Pressure)
	t.Logf("evaluate=%q", Evaluate(s, time.Now()))
}
