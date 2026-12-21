package shell

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// zombie is SZOMB in <sys/proc.h>: the state of a process that has ended
// and waits for its parent to reap it.
const zombie = 5

// process reads what the system reports of process pid: its start time,
// which tells it from any later process given the same id, and whether it
// has ended and waits to be reaped. ok is false when no process has the
// id.
func process(pid int) (start string, ended, ok bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid {
		return "", false, false
	}
	t := k.Proc.P_starttime
	return fmt.Sprintf("%d.%06d", t.Sec, t.Usec), k.Proc.P_stat == zombie, true
}

// boot names the boot the system runs in: the UUID macOS draws at each
// boot, kern.bootsessionuuid, which no change of the clock moves, unlike
// kern.boottime. ok is false when it cannot be read.
func boot() (string, bool) {
	id, err := unix.Sysctl("kern.bootsessionuuid")
	return id, err == nil && bootID(id)
}
