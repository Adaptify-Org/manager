package capacity

import (
	"context"
	"encoding/binary"
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func probe() (Sample, error) {
	s := Sample{At: time.Now(), CPUs: runtime.NumCPU()}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return s, err
	}
	lvl, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return s, err
	}
	s.Pressure = int(lvl)
	// struct loadavg { uint32 ldavg[3]; long fscale; } = 24 bytes on LP64.
	raw, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return s, err
	}
	if len(raw) != 24 {
		return s, errors.New("loadavg malformed")
	}
	scale := int64(binary.NativeEndian.Uint64(raw[16:24]))
	if scale <= 0 {
		return s, errors.New("loadavg malformed")
	}
	s.Load1 = float64(binary.NativeEndian.Uint32(raw[0:4])) / float64(scale)
	pct, err := freePercent()
	if err != nil {
		return s, err
	}
	s.TotalBytes, s.AvailBytes = total, total/100*pct
	return s, nil
}

// freePercent runs /usr/bin/memory_pressure -Q directly (no shell) with a
// minimal environment and a short timeout.
func freePercent() (uint64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/memory_pressure", "-Q")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if ctx.Err() != nil || err != nil {
		return 0, errors.New("memory_pressure failed")
	}
	for _, line := range strings.Split(string(out), "\n") {
		if _, v, ok := strings.Cut(line, "memory free percentage:"); ok {
			percent, ok := strings.CutSuffix(strings.TrimSpace(v), "%")
			if !ok {
				return 0, errors.New("free percentage malformed")
			}
			n, err := strconv.ParseUint(percent, 10, 64)
			if err != nil || n > 100 {
				return 0, errors.New("free percentage malformed")
			}
			return n, nil
		}
	}
	return 0, errors.New("free percentage missing")
}
