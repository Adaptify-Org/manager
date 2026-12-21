// Package capacity gates optional unattended cold Actor activations.
//
// Acquire takes a nonblocking cross-process slot (flock on a numbered file in
// the private Manager home), then runs a conservative live host-pressure check.
// It never waits: any error, unknown, malformed or stale signal defers (fails
// closed) with a short reason that contains no paths.
package capacity

import (
	"math"
	"time"
)

// Admission thresholds. All must hold for a cold activation to proceed.
const (
	MinAvailPercent = 20              // available memory >= 20% of total memory
	MinAvailBytes   = 1 << 30         // and available memory >= 1 GiB
	MaxLoadPerCPU   = 0.75            // 1-minute load average / logical CPUs <= 0.75
	MaxSampleAge    = 2 * time.Second // sample older than this (or from the future) is stale
	MaxLimit        = 16              // sanity cap on slot count
	probeTimeout    = 1500 * time.Millisecond
)

// Memory pressure levels (Darwin kern.memorystatus_vm_pressure_level values).
const (
	PressureUnknown  = 0
	PressureNormal   = 1
	PressureWarn     = 2
	PressureCritical = 4
)

// Sample is one live host measurement.
//
// Linux: MemTotal/MemAvailable from /proc/meminfo, load from /proc/loadavg;
// Linux has no consulted pressure-level signal, so Pressure is PressureNormal.
// Darwin: hw.memsize, vm.loadavg, kern.memorystatus_vm_pressure_level, and
// AvailBytes = total * "memory free percentage" from /usr/bin/memory_pressure -Q.
type Sample struct {
	At         time.Time
	TotalBytes uint64
	AvailBytes uint64
	Load1      float64
	CPUs       int
	Pressure   int
}

// Evaluate is the pure admission policy. It returns "" to admit, otherwise a
// short reason to defer.
func Evaluate(s Sample, now time.Time) string {
	switch {
	case s.At.IsZero() || s.At.After(now) || now.Sub(s.At) > MaxSampleAge:
		return "capacity: stale sample"
	case s.TotalBytes == 0 || s.AvailBytes > s.TotalBytes || s.CPUs < 1 ||
		s.Load1 < 0 || math.IsNaN(s.Load1) || math.IsInf(s.Load1, 0):
		return "capacity: malformed sample"
	case s.Pressure != PressureNormal:
		return "capacity: memory pressure"
	case s.AvailBytes < MinAvailBytes ||
		float64(s.AvailBytes)*100 < float64(s.TotalBytes)*MinAvailPercent:
		return "capacity: low memory"
	case s.Load1/float64(s.CPUs) > MaxLoadPerCPU:
		return "capacity: high load"
	}
	return ""
}

// Acquire tries to take one of limit cold-worker slots under home (an existing
// private 0700 directory owned by the current user) and admits only if the
// host is not under pressure. On success release is non-nil, idempotent, and
// must be called when the cold worker ends; the lock also vanishes if the
// process dies. On failure release is nil and reason is short. Never blocks
// (the Darwin probe subprocess is bounded by a 1.5s timeout).
func Acquire(home string, limit int) (release func(), reason string) {
	if limit < 1 || limit > MaxLimit {
		return nil, "capacity: invalid limit"
	}
	release, reason = acquireSlot(home, limit)
	if release == nil {
		return nil, reason
	}
	s, err := probe()
	if err != nil {
		release()
		return nil, "capacity: probe unavailable"
	}
	if r := Evaluate(s, time.Now()); r != "" {
		release()
		return nil, r
	}
	return release, ""
}
