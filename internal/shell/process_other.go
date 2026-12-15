//go:build !darwin

package shell

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// process reads what the system reports of process pid in
// /proc/PID/stat: its start time in clock ticks since boot, field 22,
// which tells it from any later process given the same id, and whether it
// has ended and waits to be reaped, Z or X in field 3. ok is false when no
// process has the id.
func process(pid int) (start string, ended, ok bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	// Field 2, the command's name, sits in parentheses and may hold spaces
	// and parentheses itself, so fields count from the last one.
	i := bytes.LastIndexByte(data, ')')
	if err != nil || i < 0 {
		return "", false, false
	}
	fields := strings.Fields(string(data[i+1:]))
	if len(fields) < 20 {
		return "", false, false
	}
	return fields[19], fields[0] == "Z" || fields[0] == "X", true
}
