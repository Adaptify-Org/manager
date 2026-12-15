package shell

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// exitPoll is how often a listed command's leader is checked for its end.
// The command's answer waits at most this long past the end, and a look
// at the process table a hundred times a second costs nothing a person
// notices.
const exitPoll = 10 * time.Millisecond

// entryLimit is the most Manager reads of a listed entry. The boot and
// the start time it holds take about 60 bytes.
const entryLimit = 128

// errSpared refuses a signal that would reach a process group Manager must
// never end.
var errSpared = errors.New("Manager sent no signal: the process group is Manager's own, its session leader's or the terminal's foreground group, or its id is 1 or below. If a process there must end, end it yourself with kill")

// KillGroup sends sig to the process group pgid. It sends nothing, and
// answers errSpared, for an id of 1 or below, which kill reads as every
// process or the caller's own group, for Manager's own process or group,
// for its session leader's and for the terminal's foreground group.
// Satisfies: S1.13.1.
func KillGroup(pgid int, sig syscall.Signal) error {
	if spared(pgid) {
		return errSpared
	}
	return syscall.Kill(-pgid, sig)
}

// spared reports whether id names a process or group that no signal of
// Manager's may reach. A session it cannot read spares every id.
func spared(id int) bool {
	sid, err := unix.Getsid(0)
	return err != nil || id <= 1 || id == os.Getpid() || id == syscall.Getpgrp() || id == sid || id == foreground()
}

// foreground is the foreground process group of Manager's controlling
// terminal, or 0 when it has none.
func foreground() int {
	tty, err := os.Open("/dev/tty")
	if err != nil {
		return 0
	}
	defer tty.Close()
	pgid, err := unix.IoctlGetInt(int(tty.Fd()), unix.TIOCGPGRP)
	if err != nil {
		return 0
	}
	return pgid
}

// procStat reads a process's line of /proc/PID/stat, as Linux writes it:
// its start time in clock ticks since boot, field 22, which tells it from
// any later process given the same id, and whether it has ended and waits
// to be reaped, Z or X in field 3. ok is false for a line it cannot read.
func procStat(line []byte) (start string, ended, ok bool) {
	// Field 2, the command's name, sits in parentheses and may hold spaces
	// and parentheses itself, so fields count from the last one.
	i := bytes.LastIndexByte(line, ')')
	if i < 0 {
		return "", false, false
	}
	fields := strings.Fields(string(line[i+1:]))
	if len(fields) < 20 {
		return "", false, false
	}
	return fields[19], fields[0] == "Z" || fields[0] == "X", true
}

// current reports whether process pid is still the one an entry names.
// The entry holds the boot it was written in and the process's start time
// then. An id alone is no identity: once its process is reaped, the system
// may give it to another. Nor is a start time from another boot: Linux
// counts it in ticks since boot, so a process of a later boot can have the
// same id and start time. So an entry from another boot names no process,
// nor does one that names no boot, as entries an earlier Manager wrote do,
// nor any entry while Manager cannot read the boot it runs in.
func current(pid int, entry string) bool {
	id, start, ok := strings.Cut(entry, " ")
	this, known := boot()
	now, _, live := process(pid)
	return ok && known && id == this && live && now == start
}

// bootID reports whether id can name a boot in an entry: not empty, at
// most 64 bytes, and without the space that ends it or a control
// character.
func bootID(id string) bool {
	return id != "" && len(id) <= 64 && !strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// awaitEnd waits until process pid, a child its caller has yet to reap,
// has ended. It reaps nothing, so the id, and the group it leads, stay the
// caller's until its Wait. An unreaped child stays in the process table,
// so one that is not there has ended too.
func awaitEnd(pid int) {
	for _, ended, ok := process(pid); ok && !ended; _, ended, ok = process(pid) {
		time.Sleep(exitPoll)
	}
}

// owned reports whether Manager's user owns the file info describes.
func owned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// ownFolder reports whether dir is a folder, not a link to one, that
// Manager's user owns and no one else may enter.
func ownFolder(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0077 == 0 && owned(info)
}

// openEntry opens a listed entry and reads what it holds. Only a
// regular file of mode 0600 that Manager's user owns counts. It follows no
// link and waits on no pipe.
func openEntry(path string) (*os.File, string, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "", false
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && owned(info) {
		data, err := io.ReadAll(io.LimitReader(f, entryLimit))
		if err == nil && len(data) > 0 {
			return f, string(data), true
		}
	}
	f.Close()
	return nil, "", false
}

// placeEntry lists process pid at path, in a folder only Manager's user
// may enter. It writes the boot Manager runs in and the process's start
// time, apart by a space, into a new file of mode 0600 beside path, locks
// that file when lock is set, and only then moves it to path, so no entry
// is ever seen without them, or a server's without its lock. It replaces
// an entry that an ended process with the same id left at path. It lists
// nothing when it cannot read the boot, since no reader could then end
// what it lists.
func placeEntry(path string, pid int, lock bool) (*os.File, error) {
	start, _, ok := process(pid)
	id, known := boot()
	if !ok || !known || !ownFolder(filepath.Dir(path)) {
		return nil, errUnlisted
	}
	temp := filepath.Join(filepath.Dir(path), "new-"+filepath.Base(path))
	_ = os.Remove(temp)
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, errUnlisted
	}
	if f.Chmod(0600) != nil {
		err = errUnlisted
	} else if _, err = io.WriteString(f, id+" "+start); err == nil && lock {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		f.Close()
		_ = os.Remove(temp)
		return nil, errUnlisted
	}
	return f, nil
}
