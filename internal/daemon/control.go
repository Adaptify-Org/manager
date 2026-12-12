package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"manager/internal/project"
)

// Status describes one Manager home. The PID is for display only.
type Status struct {
	State    string `json:"status"`
	PID      int    `json:"pid,omitempty"`
	Projects int    `json:"projects"`
	Problems int    `json:"problems"`
}

var stopped = Status{State: "stopped"}

// Query only contacts an existing private socket. A stale socket is
// replaced exclusively by a new daemon holding the home lock.
func Query(home string, stop bool) (Status, error) {
	if err := project.CheckHome(home); errors.Is(err, os.ErrNotExist) {
		return stopped, nil
	} else if err != nil {
		return Status{}, err
	}
	path := filepath.Join(home, "daemon.sock")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return stopped, nil
	}
	if err != nil {
		return Status{}, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return Status{}, errors.New("daemon.sock is not a socket")
	}
	c, err := net.DialTimeout("unix", path, time.Second)
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
		return stopped, nil
	}
	if err != nil {
		return Status{}, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	if err := json.NewEncoder(c).Encode(stop); err != nil {
		return Status{}, err
	}
	var reply Status
	err = json.NewDecoder(io.LimitReader(c, 1024)).Decode(&reply)
	return reply, err
}

// Serve owns one socket per private home. The kernel drops the lock on
// exit. Stopping the monitor never signals a worker or a session.
func Serve(ctx context.Context, home string) error {
	if err := project.CheckHome(home); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(home, "daemon.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	path := filepath.Join(home, "daemon.sock")
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	cancel := context.AfterFunc(ctx, func() { listener.Close() })
	defer cancel()
	if _, err := fmt.Println("ready"); err != nil {
		return err
	}
	os.Stdout.Close()

	m := monitor{home: home, exe: exe}
	var status Status
	var next time.Time
	for ctx.Err() == nil {
		if !time.Now().Before(next) {
			status = m.sweep()
			next = time.Now().Add(time.Second)
		}
		listener.SetDeadline(next)
		conn, err := listener.AcceptUnix()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		conn.SetDeadline(time.Now().Add(time.Second))
		var stop bool
		if err := json.NewDecoder(io.LimitReader(conn, 16)).Decode(&stop); err == nil {
			if stop {
				listener.Close()
				lock.Close()
				status = stopped
			}
			json.NewEncoder(conn).Encode(status)
		}
		conn.Close()
		if stop {
			return nil
		}
	}
	return nil
}
