package shell

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Adopt names the workspace this one takes over the first time it is locked
// with nothing of its own: the same Actor's workspace under the earlier key,
// which also held the model and the account.
func (c Config) Adopt(home string, before [sha256.Size]byte) Config {
	if c.Persist {
		c.legacy = filepath.Join(home, "workspaces", fmt.Sprintf("%x", before))
	}
	return c
}

// adopt runs under the workspace's own lock and holds the earlier one for its
// whole duration, so no session saves there meanwhile. What it writes under
// the new key is the only record, so it runs at most once. It checks the
// earlier save and writes it again under the new name, which its hash covers,
// and keeps the earlier file. A development copy is moved, so the host never
// copies files an agent wrote. A damaged save is left and fails the shell as
// restore does. A review copy adopts nothing.
func (s *Session) adopt() error {
	c, part := s.config, ".snapshot"
	if c.Checkout != (Checkout{}) {
		part = ".dev"
	}
	if c.legacy == "" || c.review || exists(c.store+part) || !exists(c.legacy+part) {
		return nil
	}
	earlier := Session{config: Config{store: c.legacy}}
	if err := earlier.acquire(); err != nil {
		return err
	}
	defer earlier.Close()
	if part == ".dev" {
		if os.Rename(c.legacy+part, c.store+part) != nil {
			return unavailable
		}
		return nil
	}
	f, n, err := earlier.config.snapshot()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return restoreFailed
	}
	defer f.Close()
	if c.publish(io.NewSectionReader(f, 0, n)) != nil {
		return restoreFailed
	}
	return nil
}

// exists counts a path that cannot be checked as present, so doubt never
// means start empty.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// publish writes a whole save under this workspace's name in one rename.
func (c Config) publish(archive io.Reader) error {
	f, err := os.CreateTemp(filepath.Dir(c.store), ".saving-*")
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()
	hash := sha256.New()
	io.WriteString(hash, filepath.Base(c.store))
	if _, err := io.Copy(io.MultiWriter(f, hash), archive); err != nil {
		return err
	}
	if _, err := f.Write(hash.Sum(nil)); err != nil || f.Sync() != nil || f.Close() != nil {
		return saveFailed
	}
	return os.Rename(f.Name(), c.store+".snapshot")
}
