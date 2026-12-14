package shell

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An entry holds a regular file's text, or another kind's link target.
type entry struct {
	kind       byte
	name, text string
}

// saved publishes a save as save does: the archive, then its keyed hash.
func saved(t *testing.T, c Config, entries ...entry) string {
	t.Helper()
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	for _, e := range entries {
		h := tar.Header{Typeflag: e.kind, Name: e.name, Mode: 0600, Linkname: e.text}
		if e.kind == tar.TypeReg {
			h.Size, h.Linkname = int64(len(e.text)), ""
		}
		if w.WriteHeader(&h) != nil {
			t.Fatal("bad entry", e.name)
		}
		w.Write([]byte(e.text[:h.Size]))
	}
	w.Close()
	sum := sha256.Sum256(append([]byte(filepath.Base(c.store)), archive.Bytes()...))
	path := c.store + ".snapshot"
	if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, append(archive.Bytes(), sum[:]...), 0600) != nil {
		t.Fatal("cannot save", path)
	}
	return path
}

// Only a regular MEMORY.md at the root of the last save becomes notes. A
// link, device or directory under that name, the same name elsewhere and a
// linked save or workspace directory give none. Development, review and
// temporary shells read nothing.
// Verifies: F1.23.
func TestNotesRegularFileOnly(t *testing.T) {
	home := t.TempDir()
	c := Config{Persist: true}.Bind(home, sha256.Sum256([]byte("notes")))
	if notes, ok := c.Notes(); !ok || notes != "" {
		t.Fatal("notes without a save", notes)
	}
	notes := entry{tar.TypeReg, "./MEMORY.md", "continue\n"}
	for i, entries := range [][]entry{
		{{tar.TypeDir, "./", ""}, notes, {tar.TypeReg, "./src/MEMORY.md", "nested"}},
		{{tar.TypeReg, "./value", "linked"}, {tar.TypeLink, "./MEMORY.md", "./value"}},
		{{tar.TypeSymlink, "./MEMORY.md", "value"}},
		{{tar.TypeDir, "./MEMORY.md/", ""}, {tar.TypeReg, "./MEMORY.md/inside", "inside"}},
		{{tar.TypeChar, "./MEMORY.md", ""}},
		{{tar.TypeReg, "./src/MEMORY.md", "nested"}},
		{notes, {tar.TypeSymlink, "./MEMORY.md", "value"}},
	} {
		saved(t, c, entries...)
		if got, ok := c.Notes(); !ok || (i == 0) != (got == notes.text) || i > 0 && got != "" {
			t.Errorf("case %d: got %q", i, got)
		}
	}
	path := saved(t, c, notes)
	dev, temporary := c, c
	dev.Checkout.Root, temporary.Persist = home, false
	for _, other := range []Config{dev, temporary, c.Review("process")} {
		if got, ok := other.Notes(); ok || got != "" {
			t.Fatal("read notes outside a persistent workspace")
		}
	}
	moved := Config{Persist: true}.Bind(t.TempDir(), sha256.Sum256([]byte("notes")))
	redirect := t.TempDir()
	if os.Remove(path) != nil || os.Symlink(saved(t, moved, notes), path) != nil ||
		os.Symlink(filepath.Dir(moved.store), filepath.Join(redirect, "workspaces")) != nil {
		t.Fatal("cannot link")
	}
	for _, linked := range []Config{c, moved.Bind(redirect, sha256.Sum256([]byte("notes")))} {
		if got, ok := linked.Notes(); !ok || got != "" {
			t.Fatal("followed a symlink", got)
		}
	}
}

// A save that fails its recorded hash gives the model no notes, and the
// shell still refuses to restore it.
// Verifies: F1.23, F1.20.
func TestNotesDamagedSnapshot(t *testing.T) {
	c := Config{Persist: true}.Bind(t.TempDir(), sha256.Sum256([]byte("notes")))
	path := saved(t, c, entry{tar.TypeReg, "./MEMORY.md", "continue\n"})
	data, err := os.ReadFile(path)
	if notes, _ := c.Notes(); err != nil || notes != "continue\n" {
		t.Fatal("missing notes", notes, err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if notes, ok := c.Notes(); !ok || notes != "" {
		t.Fatal("trusted a damaged save", notes)
	}
	if _, _, err := c.snapshot(); !errors.Is(err, restoreFailed) {
		t.Fatal("restore would accept a damaged save", err)
	}
}

// Long notes arrive as whole lines within 8 KiB and end with a line saying
// they were cut. Notes that are not UTF-8 arrive as that marker alone.
// Verifies: F1.23.
func TestNotesLimit(t *testing.T) {
	c := Config{Persist: true}.Bind(t.TempDir(), sha256.Sum256([]byte("notes")))
	line := strings.Repeat("x", 99) + "\n"
	for text, want := range map[string]string{
		strings.Repeat(line, 81) + "y\n":    strings.Repeat(line, 81) + "y\n",
		strings.Repeat(line, 100):           strings.Repeat(line, 81) + notesCut,
		strings.Repeat("x", notesLimit+1):   notesCut,
		"ok\n\xff\n":                        notesText,
		"\xff\n" + strings.Repeat(line, 90): notesText,
	} {
		saved(t, c, entry{tar.TypeReg, "./MEMORY.md", text})
		if notes, ok := c.Notes(); !ok || notes != want || len(notes) > notesLimit {
			t.Errorf("%d bytes: got %d bytes ending %q", len(text), len(notes), notes[max(0, len(notes)-20):])
		}
	}
}
