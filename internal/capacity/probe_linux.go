package capacity

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func probe() (Sample, error) {
	s := Sample{At: time.Now(), CPUs: runtime.NumCPU(), Pressure: PressureNormal}
	mem, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return s, err
	}
	haveAvail := false
	for _, line := range strings.Split(string(mem), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil || v > 1<<50 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			s.TotalBytes = v * 1024
		case "MemAvailable:":
			s.AvailBytes, haveAvail = v*1024, true
		}
	}
	if s.TotalBytes == 0 || !haveAvail {
		return s, errors.New("meminfo incomplete")
	}
	la, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return s, err
	}
	f := strings.Fields(string(la))
	if len(f) < 1 {
		return s, errors.New("loadavg malformed")
	}
	s.Load1, err = strconv.ParseFloat(f[0], 64)
	return s, err
}
