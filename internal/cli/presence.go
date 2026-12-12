package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// A live session holds a private lock between turns. Listing agents probes
// the lock without connecting to a conversation or resetting its timeout.
// Satisfies: F2.7.
func markSession(dir, name, id string) (func(), error) {
	path := filepath.Join(dir, "s-"+id+"."+name+".open")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	release := func() {
		os.Remove(path)
		f.Close()
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func openSessions(dir string) (map[string][]string, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sessions := make(map[string][]string)
	for _, entry := range files {
		base, ok := strings.CutSuffix(entry.Name(), ".open")
		if !ok || !entry.Type().IsRegular() || !strings.HasPrefix(base, "s-") {
			continue
		}
		id, name, ok := strings.Cut(base[2:], ".")
		if !ok || !sessionID.MatchString(id) {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, entry.Name()), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			sessions[name] = append(sessions[name], id)
		} else if err != nil {
			return nil, err
		}
	}
	return sessions, nil
}
