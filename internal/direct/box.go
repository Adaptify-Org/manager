package direct

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// Startup facts only. Never use these approximate observations to grant access,
// enforce limits, or infer Internet reachability from a network interface.
type boxInfo struct {
	Arch     string  `json:"manager_arch"`
	BashArch string  `json:"bash_arch,omitempty"`
	CPUs     int     `json:"logical_cpus"`
	Quota    float64 `json:"cpu_quota,omitempty"`
	RAM      string  `json:"physical_ram,omitempty"`
	Memory   string  `json:"memory_limit,omitempty"`
	Swap     string  `json:"swap_limit,omitempty"`
	Free     string  `json:"cwd_fs_available,omitempty"`
	Writable *bool   `json:"cwd_writable,omitempty"`
	Network  string  `json:"network,omitempty"`
	Deadline string  `json:"turn_deadline_utc,omitempty"`
}

func boxSize(n uint64) string {
	for i, unit := range []string{"TiB", "GiB", "MiB", "KiB"} {
		scale := uint64(1) << (40 - 10*i)
		if n >= scale {
			return fmt.Sprintf("%.4g %s", float64(n)/float64(scale), unit)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func inspectBox(cwd string, deadline time.Time) boxInfo {
	b := boxInfo{Arch: runtime.GOARCH, CPUs: runtime.NumCPU()}
	if !deadline.IsZero() {
		b.Deadline = deadline.UTC().Format(time.RFC3339)
	}
	var fs unix.Statfs_t
	if unix.Statfs(cwd, &fs) == nil && fs.Bsize > 0 && int64(fs.Bavail) >= 0 && uint64(fs.Bavail) <= ^uint64(0)/uint64(fs.Bsize) {
		b.Free = boxSize(uint64(fs.Bavail) * uint64(fs.Bsize))
	}
	err := unix.Faccessat(unix.AT_FDCWD, cwd, unix.W_OK|unix.X_OK, unix.AT_EACCESS)
	if err == nil || errors.Is(err, unix.EACCES) || errors.Is(err, unix.EROFS) {
		writable := err == nil
		b.Writable = &writable
	}
	if interfaces, err := net.Interfaces(); err == nil {
		b.Network = "no non-loopback interface up"
		for _, nic := range interfaces {
			if nic.Flags&net.FlagUp != 0 && nic.Flags&net.FlagLoopback == 0 {
				b.Network = "non-loopback interface up"
				break
			}
		}
	}
	b.platform()
	return b
}
