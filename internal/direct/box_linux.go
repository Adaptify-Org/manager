package direct

import (
	"debug/elf"
	"encoding/binary"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
)

func (b *boxInfo) platform() {
	// In a translated task image native Manager and Bash can use different ISAs.
	if f, err := os.Open("/bin/bash"); err == nil {
		var hdr [20]byte
		_, err = io.ReadFull(f, hdr[:])
		f.Close()
		if err == nil && string(hdr[:4]) == elf.ELFMAG && hdr[elf.EI_DATA] == byte(elf.ELFDATA2LSB) {
			switch elf.Machine(binary.LittleEndian.Uint16(hdr[18:])) {
			case elf.EM_AARCH64:
				b.BashArch = "arm64"
			case elf.EM_X86_64:
				b.BashArch = "amd64"
			}
			if b.BashArch == b.Arch {
				b.BashArch = ""
			}
		}
	}
	root, err := os.OpenRoot("/sys/fs/cgroup")
	if err != nil {
		return
	}
	defer root.Close()
	group, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return
	}
	b.cgroupLimits(string(group), func(name string) string {
		f, err := root.Open(name)
		if err != nil {
			return ""
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 128))
		if err != nil || len(data) == 128 {
			return ""
		}
		return strings.TrimSpace(string(data))
	})
	// Docker can set a nonzero swap quota even on a host with no swap.
	if f, err := os.Open("/proc/meminfo"); err == nil {
		data, err := io.ReadAll(io.LimitReader(f, 4096))
		f.Close()
		if err == nil {
			b.checkSwap(string(data))
		}
	}
}

func (b *boxInfo) checkSwap(meminfo string) {
	for line := range strings.SplitSeq(meminfo, "\n") {
		if value, ok := strings.CutPrefix(line, "SwapTotal:"); ok {
			f := strings.Fields(value)
			if len(f) == 2 && f[0] == "0" && f[1] == "kB" {
				b.Swap = "0 B"
			}
			return
		}
	}
}

// Use finite limits at the current cgroup v2 node and its visible ancestors.
// A quota counts CPU time, not logical CPUs. Zero swap is a real constraint.
func (b *boxInfo) cgroupLimits(group string, read func(string) string) {
	for line := range strings.SplitSeq(group, "\n") {
		dir, ok := strings.CutPrefix(line, "0::/")
		if !ok {
			continue
		}
		if dir != "" && (path.Clean(dir) != dir || dir == ".." || strings.HasPrefix(dir, "../") || strings.HasPrefix(dir, "/") || strings.Count(dir, "/") >= 16) {
			return
		}
		var memory, swap *uint64
		minimum := func(name string, prev *uint64) *uint64 {
			n, err := strconv.ParseUint(read(path.Join(dir, name)), 10, 64)
			if err == nil && (prev == nil || n < *prev) {
				return &n
			}
			return prev
		}
		for {
			memory = minimum("memory.max", memory)
			swap = minimum("memory.swap.max", swap)
			fields := strings.Fields(read(path.Join(dir, "cpu.max")))
			if len(fields) == 2 {
				q, e1 := strconv.ParseUint(fields[0], 10, 64)
				period, e2 := strconv.ParseUint(fields[1], 10, 64)
				if e1 == nil && e2 == nil && q > 0 && period > 0 {
					cpus := float64(q) / float64(period)
					if b.Quota == 0 || cpus < b.Quota {
						b.Quota = cpus
					}
				}
			}
			if dir == "" || dir == "." {
				break
			}
			dir = path.Dir(dir)
		}
		if memory != nil {
			b.Memory = boxSize(*memory)
		}
		if swap != nil {
			b.Swap = boxSize(*swap)
		}
		return
	}
}
