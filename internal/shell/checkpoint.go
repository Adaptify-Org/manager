package shell

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"manager/internal/project"
)

// The tmpfs holds 64 MiB. Allow bounded room for tar headers and padding.
// The host transports bytes only. All packing and extraction happen inside
// the same non-root container as the commands, never in the host filesystem.
const archiveLimit = 72 << 20

var (
	busyWorkspace = errors.New("saved workspace in use by another session")
	restoreFailed = errors.New("cannot restore saved workspace")
	saveFailed    = errors.New("cannot save workspace, previous checkpoint retained")
)

// Bind scopes persistence to a private registry and a digest of the host's
// approved Actor, profiles and application project. No path comes from YAML.
// Satisfies: F1.20.
func (c Config) Bind(home string, scope [sha256.Size]byte) Config {
	if c.Persist {
		c.store = filepath.Join(home, "workspaces", fmt.Sprintf("%x", scope))
	}
	return c
}

func (s *Session) acquire() error {
	var err error
	s.lock, err = LockWorkspace(s.config.store)
	return err
}

// WorkspaceBusy distinguishes contention from a damaged lock.
func WorkspaceBusy(err error) bool { return errors.Is(err, busyWorkspace) }

// LockWorkspace serializes writers in an owner-only workspace store. The
// caller derives base from its own grant, never from a task description.
func LockWorkspace(base string) (*os.File, error) {
	if !filepath.IsAbs(base) {
		return nil, unavailable
	}
	dir := filepath.Dir(base)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, unavailable
	}
	if project.CheckHome(dir) != nil {
		return nil, unavailable
	}
	lock, err := os.OpenFile(base+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, unavailable
	}
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		lock.Close()
		return nil, unavailable
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, busyWorkspace
		}
		return nil, unavailable
	}
	return lock, nil
}

// An existing but unreadable or damaged checkpoint never means start empty.
func (s *Session) restore(ctx context.Context) error {
	path := s.config.store + ".snapshot"
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return s.docker(ctx, "exec", s.name, "/bin/sh", "-c", "test -x /bin/tar").Run()
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return restoreFailed
	}
	n := info.Size() - sha256.Size
	if n < 1024 || n > archiveLimit || n%512 != 0 {
		return restoreFailed
	}
	hash := sha256.New()
	io.WriteString(hash, filepath.Base(s.config.store))
	if _, err := io.CopyN(hash, f, n); err != nil {
		return err
	}
	var sum [sha256.Size]byte
	if _, err := io.ReadFull(f, sum[:]); err != nil || !bytes.Equal(sum[:], hash.Sum(nil)) {
		return restoreFailed
	}
	cmd := s.docker(ctx, "exec", "-i", s.name, "/bin/tar", "-xf", "-")
	cmd.Stdin = io.NewSectionReader(f, 0, n)
	return cmd.Run()
}

// Keep the lock across commands. Publish a complete snapshot in one rename,
// so a failed copy, disconnect or full disk leaves the last save intact.
func (s *Session) save(ctx context.Context) error {
	base := s.config.store
	f, err := os.CreateTemp(filepath.Dir(base), ".saving-*")
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hash := sha256.New()
	io.WriteString(hash, filepath.Base(base))
	out := &archiveWriter{dest: io.MultiWriter(f, hash), cancel: cancel}
	cmd := s.docker(ctx, "exec", s.name, "/bin/tar", "-cf", "-", ".")
	cmd.Stdout = out
	if err := cmd.Run(); err != nil || out.size < 1024 || out.size%512 != 0 {
		return saveFailed
	}
	if _, err := f.Write(hash.Sum(nil)); err != nil || f.Sync() != nil || f.Close() != nil || ctx.Err() != nil {
		return saveFailed
	}
	return os.Rename(f.Name(), base+".snapshot")
}

type archiveWriter struct {
	dest   io.Writer
	size   int
	cancel context.CancelFunc
}

func (w *archiveWriter) Write(data []byte) (int, error) {
	if len(data) > archiveLimit-w.size {
		w.cancel()
		return 0, saveFailed
	}
	n, err := w.dest.Write(data)
	w.size += n
	if err != nil {
		w.cancel()
	}
	return n, err
}
