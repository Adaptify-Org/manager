//go:build !darwin

package shell

import (
	"os"
	"strconv"
	"strings"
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

// boot names the boot the system runs in: the random UUID Linux draws at
// each boot, in /proc/sys/kernel/random/boot_id. ok is false when it
// cannot be read.
func boot() (string, bool) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	id := strings.TrimSpace(string(data))
	return id, err == nil && bootID(id)
}
