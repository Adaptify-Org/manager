//go:build linux || darwin

package capacity

import (
	"fmt"
	"sync"

	"golang.org/x/sys/unix"
)

// acquireSlot takes an exclusive nonblocking flock on the first free
// ".cold-slot-N.lock" (N < limit) in home. flock locks belong to the open file
// description, so they exclude other processes and other opens in this
// process, are released by the kernel on process death, and are not inherited
// across exec (O_CLOEXEC). Only the slot file may be created; never directories.
func acquireSlot(home string, limit int) (func(), string) {
	dfd, err := unix.Open(home, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, "capacity: home unavailable"
	}
	defer unix.Close(dfd)
	uid := uint32(unix.Getuid())
	var st unix.Stat_t
	if unix.Fstat(dfd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uid || st.Mode&0o077 != 0 {
		return nil, "capacity: home not private"
	}
	for i := 0; i < limit; i++ {
		fd, err := unix.Openat(dfd, fmt.Sprintf(".cold-slot-%d.lock", i),
			unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
		if err != nil {
			return nil, "capacity: slot unavailable"
		}
		if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG ||
			st.Uid != uid || st.Nlink != 1 || st.Mode&0o077 != 0 {
			unix.Close(fd)
			return nil, "capacity: slot invalid"
		}
		err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			var once sync.Once
			return func() { once.Do(func() { unix.Close(fd) }) }, ""
		}
		unix.Close(fd)
		if err != unix.EWOULDBLOCK {
			return nil, "capacity: lock failed"
		}
	}
	return nil, "capacity: all slots busy"
}
