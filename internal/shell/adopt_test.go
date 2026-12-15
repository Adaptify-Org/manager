package shell

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A workspace with nothing of its own adopts the same Actor's save under the
// earlier key once: it checks it, writes it under its own name and keeps the
// earlier file. A live session there or a damaged save stops it, and the
// notes shown are the ones the shell restores.
// Verifies: F1.20, F1.23.
func TestWorkspaceAdoption(t *testing.T) {
	home := t.TempDir()
	pair := func(name string) (Config, Config) {
		before := sha256.Sum256([]byte(name + " v1"))
		return Config{Persist: true}.Bind(home, before), Config{Persist: true}.Bind(home, sha256.Sum256([]byte(name))).Adopt(home, before)
	}
	notes := entry{tar.TypeReg, "./MEMORY.md", "continue\n"}
	earlier, c := pair("builder")
	path := saved(t, earlier, notes)
	kept, err := os.ReadFile(path)
	if got, _ := c.Notes(); err != nil || got != notes.text {
		t.Fatal("notes before adoption", got, err)
	}
	live, next, again := Session{config: earlier}, Session{config: c}, Session{config: c}
	defer live.Close()
	defer next.Close()
	defer again.Close()
	if err := live.acquire(); err != nil {
		t.Fatal(err)
	}
	if err := next.acquire(); !errors.Is(err, busyWorkspace) || exists(c.store+".snapshot") {
		t.Fatal("adopted under a live session", err)
	}
	live.Close()
	if err := next.acquire(); err != nil {
		t.Fatal("adoption", err)
	}
	f, n, err := c.snapshot()
	if err != nil || n != int64(len(kept)-sha256.Size) {
		t.Fatal("adopted save fails its own check", err)
	}
	f.Close()
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, kept) {
		t.Fatal("changed the earlier save")
	}
	next.Close()
	// Once adopted, the earlier key is never read again.
	saved(t, earlier, entry{tar.TypeReg, "./MEMORY.md", "stale\n"})
	if err := again.acquire(); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Notes(); got != notes.text {
		t.Fatal("read the earlier key again", got)
	}

	earlier, damaged := pair("damaged")
	data, err := os.ReadFile(saved(t, earlier, notes))
	data[len(data)-1] ^= 1
	if err != nil || os.WriteFile(earlier.store+".snapshot", data, 0600) != nil {
		t.Fatal("cannot damage the save")
	}
	broken := Session{config: damaged}
	defer broken.Close()
	if err := broken.acquire(); !errors.Is(err, restoreFailed) || exists(damaged.store+".snapshot") {
		t.Fatal("adopted a damaged save", err)
	}
	if got, err := os.ReadFile(earlier.store + ".snapshot"); err != nil || !bytes.Equal(got, data) {
		t.Fatal("changed the damaged save")
	}
	if got, _ := damaged.Notes(); got != notesHidden {
		t.Fatal("notes from a damaged save", got)
	}

	// A development copy moves with its files. A review copy takes nothing,
	// and nothing under the earlier key starts empty and writes nothing there.
	earlier, dev := pair("dev")
	dev.Checkout.Root, earlier.Checkout.Root = home, home
	if os.MkdirAll(filepath.Join(earlier.store+".dev", "repo"), 0700) != nil {
		t.Fatal("cannot create the copy")
	}
	review, fresh := Session{config: dev.Review("process")}, Session{config: Config{Persist: true}.Bind(home, [32]byte{1}).Adopt(home, [32]byte{2})}
	defer review.Close()
	defer fresh.Close()
	if review.acquire() != nil || !exists(earlier.store+".dev") || fresh.acquire() != nil || exists(fresh.config.legacy+".lock") {
		t.Fatal("a review or a new workspace took over files")
	}
	moved := Session{config: dev}
	defer moved.Close()
	if err := moved.acquire(); err != nil || exists(earlier.store+".dev") || !exists(filepath.Join(dev.store+".dev", "repo")) {
		t.Fatal("development copy not adopted", err)
	}
}
