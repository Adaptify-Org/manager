package direct

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// A kernel memory kill is otherwise invisible to the model: a killed worker
// behind a pipeline or in the background leaves a normal exit or a timeout.
// Read only Manager's own counter, in a private cgroup v2 namespace with
// Manager at its root (a container). Do not guess at another group's
// counters, a process name, or the cause of an exit.
func memoryKills() (uint64, bool) {
	group, err := os.ReadFile("/proc/self/cgroup")
	if err != nil || string(group) != "0::/\n" {
		return 0, false
	}
	events, err := os.ReadFile("/sys/fs/cgroup/memory.events.local")
	if err != nil {
		return 0, false
	}
	return parseMemoryKills(string(events))
}

func parseMemoryKills(events string) (uint64, bool) {
	var count uint64
	found := false
	for line := range strings.SplitSeq(events, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "oom_kill" {
			continue
		}
		if found || len(f) != 2 {
			return 0, false
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			return 0, false
		}
		count, found = n, true
	}
	return count, found
}

// The count can concern any process in the group, not only this command.
func memoryNotice(before uint64, valid bool, after uint64, ok bool) string {
	if !valid || !ok || after <= before {
		return ""
	}
	return fmt.Sprintf("\n[environment: out-of-memory kills in this cgroup during command: %d; process unknown]", after-before)
}
