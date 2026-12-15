//go:build !darwin

package shell

import (
	"os"
	"strconv"
)

// process reads what the system reports of process pid in
// /proc/PID/stat, as procStat reads it: its start time, which tells it
// from any later process given the same id, and whether it has ended and
// waits to be reaped. ok is false when no process has the id.
func process(pid int) (start string, ended, ok bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", false, false
	}
	return procStat(data)
}
