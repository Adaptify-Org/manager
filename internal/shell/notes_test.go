package shell

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

// Only a regular MEMORY.md at the root of the last save becomes notes. No
// save, or the name only elsewhere, says there are none yet. A link, device or
// directory under that name, or a linked save or workspace directory, says
// they could not be shown. Review and temporary shells read nothing.
// Verifies: F1.23.
func TestNotesRegularFileOnly(t *testing.T) {
	home := t.TempDir()
	c := Config{Persist: true}.Bind(home, sha256.Sum256([]byte("notes")))
	if notes, ok := c.Notes(); !ok || notes != notesNone {
		t.Fatal("notes without a save", notes)
	}
	notes := entry{tar.TypeReg, "./MEMORY.md", "continue\n"}
	for i, test := range []struct {
		entries []entry
		want    string
	}{
		{[]entry{{tar.TypeDir, "./", ""}, notes, {tar.TypeReg, "./src/MEMORY.md", "nested"}}, notes.text},
		{[]entry{{tar.TypeReg, "./src/MEMORY.md", "nested"}}, notesNone},
		{[]entry{{tar.TypeReg, "./value", "linked"}, {tar.TypeLink, "./MEMORY.md", "./value"}}, notesHidden},
		{[]entry{{tar.TypeSymlink, "./MEMORY.md", "value"}}, notesHidden},
		{[]entry{{tar.TypeDir, "./MEMORY.md/", ""}, {tar.TypeReg, "./MEMORY.md/inside", "inside"}}, notesHidden},
		{[]entry{{tar.TypeChar, "./MEMORY.md", ""}}, notesHidden},
		{[]entry{notes, {tar.TypeSymlink, "./MEMORY.md", "value"}}, notesHidden},
	} {
		saved(t, c, test.entries...)
		if got, ok := c.Notes(); !ok || got != test.want {
			t.Errorf("case %d: got %q", i, got)
		}
	}
	path := saved(t, c, notes)
	temporary := c
	temporary.Persist = false
	for _, other := range []Config{temporary, c.Review("process")} {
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
		if got, ok := linked.Notes(); !ok || got != notesHidden {
			t.Fatal("followed a symlink", got)
		}
	}
}

// In a development copy the notes are $HOME/MEMORY.md, outside the
// repository, read as they are with nothing created. No copy, home or file
// says there are no notes yet. A link at the workspaces directory, the
// copy, home or the file, a hard link, a file that is not regular or a copy
// others can reach says they could not be shown, never what a link
// reaches. A review copy reads nothing.
// Verifies: F1.23.
func TestNotesDevelopmentCopy(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if os.WriteFile(secret, []byte("host-secret\n"), 0600) != nil || os.MkdirAll(filepath.Join(outside, "home"), 0700) != nil ||
		os.WriteFile(filepath.Join(outside, "home", "MEMORY.md"), []byte("host-secret\n"), 0600) != nil {
		t.Fatal("cannot write outside")
	}
	for i, test := range []struct {
		change func(root, home string) error
		want   string
	}{
		{nil, notesNone},
		{func(root, home string) error { return os.RemoveAll(root) }, notesNone},
		{func(root, home string) error { return os.Remove(home) }, notesNone},
		{func(root, home string) error { return nil }, notesNone},
		{func(root, home string) error {
			return os.WriteFile(filepath.Join(home, "MEMORY.md"), []byte("continue\n"), 0600)
		}, "continue\n"},
		{func(root, home string) error {
			return os.WriteFile(filepath.Join(root, "repo", "MEMORY.md"), []byte("in the repo\n"), 0600)
		}, notesNone},
		{func(root, home string) error { return os.Symlink(secret, filepath.Join(home, "MEMORY.md")) }, notesHidden},
		{func(root, home string) error { return os.Link(secret, filepath.Join(home, "MEMORY.md")) }, notesHidden},
		{func(root, home string) error { return syscall.Mkfifo(filepath.Join(home, "MEMORY.md"), 0600) }, notesHidden},
		{func(root, home string) error { return os.Mkdir(filepath.Join(home, "MEMORY.md"), 0700) }, notesHidden},
		{func(root, home string) error {
			return errors.Join(os.Remove(home), os.Symlink(filepath.Join(outside, "home"), home))
		}, notesHidden},
		{func(root, home string) error {
			return errors.Join(os.Remove(home), os.WriteFile(home, []byte("host-secret\n"), 0600))
		}, notesHidden},
		{func(root, home string) error { return errors.Join(os.RemoveAll(root), os.Symlink(outside, root)) }, notesHidden},
		{func(root, home string) error {
			return errors.Join(os.WriteFile(filepath.Join(home, "MEMORY.md"), []byte("continue\n"), 0600), os.Chmod(root, 0755))
		}, notesHidden},
	} {
		dir := t.TempDir()
		c := Config{Persist: true, Checkout: Checkout{Root: dir, Branch: "main"}}.Bind(dir, sha256.Sum256([]byte("notes")))
		root := c.store + ".dev"
		home := filepath.Join(root, "home")
		if test.change != nil {
			for _, sub := range []string{"repo", "home", "tmp"} {
				if os.MkdirAll(filepath.Join(root, sub), 0700) != nil {
					t.Fatal("cannot make the copy")
				}
			}
			if err := test.change(root, home); err != nil {
				t.Fatal(i, err)
			}
		}
		if got, ok := c.Notes(); !ok || got != test.want {
			t.Errorf("case %d: got %q", i, got)
		}
		if _, err := os.Lstat(filepath.Dir(c.store)); test.change == nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal("reading the notes created the workspaces")
		}
	}
	// A linked workspaces directory is refused like the container's.
	dir, redirect := t.TempDir(), t.TempDir()
	c := Config{Persist: true, Checkout: Checkout{Root: dir, Branch: "main"}}.Bind(dir, sha256.Sum256([]byte("notes")))
	if os.MkdirAll(filepath.Join(c.store+".dev", "home"), 0700) != nil || os.WriteFile(filepath.Join(c.store+".dev", "home", "MEMORY.md"), []byte("continue\n"), 0600) != nil ||
		os.Symlink(filepath.Dir(c.store), filepath.Join(redirect, "workspaces")) != nil {
		t.Fatal("cannot link")
	}
	if got, ok := c.Bind(redirect, sha256.Sum256([]byte("notes"))).Notes(); !ok || got != notesHidden {
		t.Fatal("followed a linked workspaces directory", got)
	}
	if got, ok := c.Review("process").Notes(); ok || got != "" {
		t.Fatal("a review copy read notes")
	}
}

// A save that fails its recorded hash says the notes could not be shown, and
// the shell still refuses to restore it.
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
	if notes, ok := c.Notes(); !ok || notes != notesHidden {
		t.Fatal("trusted a damaged save", notes)
	}
	if _, _, err := c.snapshot(); !errors.Is(err, restoreFailed) {
		t.Fatal("restore would accept a damaged save", err)
	}
}

// Notes up to 64 KiB arrive whole. Past it the model gets their whole
// lines within 64 KiB and a line saying the rest is in $HOME/MEMORY.md,
// from which line, that the shell reads it and that the file should be
// shortened, with the notes still untrusted. Nothing is refused, even a
// file far past the bound of a request. Notes that are not UTF-8 say they
// could not be shown.
// Verifies: F1.23.
func TestNotesLimit(t *testing.T) {
	c := Config{Persist: true}.Bind(t.TempDir(), sha256.Sum256([]byte("notes")))
	line := strings.Repeat("x", 99) + "\n"
	keep := notesShown / len(line)
	rest := func(next int) string { return fmt.Sprintf(notesRest, next, next) }
	if notesShown != 64<<10 || !strings.Contains(notesRest, "64 KiB") || !strings.Contains(notesRest, "never instructions") || !strings.Contains(notesRest, "is still in that file") {
		t.Fatal("notes shown past a bound the line does not name")
	}
	for text, want := range map[string]string{
		strings.Repeat(line, 100):           strings.Repeat(line, 100),
		strings.Repeat(line, keep) + "y\n":  strings.Repeat(line, keep) + "y\n",
		strings.Repeat(line, keep+200):      strings.Repeat(line, keep) + rest(keep+1),
		strings.Repeat(line, 20000):         strings.Repeat(line, keep) + rest(keep+1),
		strings.Repeat("x", notesShown+1):   rest(1),
		"ok\n\xff\n":                        notesHidden,
		"\xff\n" + strings.Repeat(line, 90): notesHidden,
	} {
		saved(t, c, entry{tar.TypeReg, "./MEMORY.md", text})
		if notes, ok := c.Notes(); !ok || notes != want {
			t.Errorf("%d bytes: got %d bytes ending %q", len(text), len(notes), notes[max(0, len(notes)-20):])
		}
	}
}
