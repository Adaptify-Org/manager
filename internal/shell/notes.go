package shell

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"manager/internal/project"
)

// notesLimit leaves room in the shell's 16 KiB command limit to rewrite
// everything shown in one command, and keeps each run's start small.
const notesLimit = 8 << 10

// The model sees one of these instead of notes it cannot be shown, so it
// never mistakes notes it was not shown for no notes and overwrites them.
// Each names $HOME/MEMORY.md, which is /work/MEMORY.md in a container and
// lies outside the repository in a development copy.
const (
	notesCut    = "[Manager cut $HOME/MEMORY.md here to stay within 8 KiB. Keep the file shorter.]"
	notesNone   = "[No notes yet: there is no $HOME/MEMORY.md.]"
	notesHidden = "[Manager could not show $HOME/MEMORY.md. Read it with the shell before writing it.]"
)

// errUnusable stands for notes that exist but must not be shown.
var errUnusable = errors.New("notes cannot be shown")

// Notebook reports whether runs start on notes from this workspace and may
// carry on from them: a persistent workspace, saved or a development copy,
// that is not a review copy.
func (c Config) Notebook() bool {
	return c.Persist && !c.review && filepath.IsAbs(c.store)
}

// HasNotes reports whether a fresh run can start from notes: a readable
// $HOME/MEMORY.md with more than white space.
func (c Config) HasNotes() bool {
	notes, ok := c.Notes()
	return ok && notes != notesNone && notes != notesHidden && strings.TrimSpace(notes) != ""
}

// Notes reads the Actor's notes on the host, with no container and nothing
// written: the regular file MEMORY.md at the root of the last save, or
// home/MEMORY.md in a development copy. It is not ok without a persistent
// workspace or in a review copy. No save, copy or file says there are no
// notes yet. A damaged or unusable save or copy, a link, device or
// directory named MEMORY.md, or text that is not UTF-8 says the notes could
// not be shown.
func (c Config) Notes() (string, bool) {
	if !c.Notebook() {
		return "", false
	}
	read := c.savedNotes
	if c.Checkout != (Checkout{}) {
		read = c.copyNotes
	}
	data, err := read()
	if errors.Is(err, os.ErrNotExist) {
		return notesNone, true
	}
	if err != nil {
		return notesHidden, true
	}
	if len(data) > notesLimit {
		data = data[:bytes.LastIndexByte(data[:notesLimit-len(notesCut)], '\n')+1]
		data = append(data, notesCut...)
	}
	if !utf8.Valid(data) {
		return notesHidden, true
	}
	return string(data), true
}

// savedNotes reads MEMORY.md at the root of the last save, at most one
// byte past the limit.
func (c Config) savedNotes() ([]byte, error) {
	err := project.CheckHome(filepath.Dir(c.store))
	var f *os.File
	var n int64
	if err == nil {
		f, n, err = c.snapshot()
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var data []byte
	err = os.ErrNotExist
	archive := tar.NewReader(io.NewSectionReader(f, 0, n))
	for {
		h, next := archive.Next()
		if next == io.EOF {
			return data, err
		}
		if next != nil {
			return nil, next
		}
		if strings.TrimPrefix(strings.TrimSuffix(h.Name, "/"), "./") != "MEMORY.md" {
			continue
		}
		// Extraction keeps the last entry for a path. Never follow a link.
		data, err = nil, errUnusable
		if h.Typeflag == tar.TypeReg {
			if data, err = io.ReadAll(io.LimitReader(archive, notesLimit+1)); err != nil {
				return nil, err
			}
		}
	}
}

// copyNotes reads home/MEMORY.md in the development copy, at most one byte
// past the limit. The Actor's commands can write, rename and link anything
// in the copy, and Manager runs as the same user without the sandbox, so
// each step opens one name without following a link: the workspaces
// directory, the copy's root, both private to this user, then home and
// the file, which must be regular with no other link. It never creates
// the copy.
func (c Config) copyNotes() ([]byte, error) {
	dir, err := openDir(unix.AT_FDCWD, filepath.Dir(c.store), true)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	root, err := openDir(dir, filepath.Base(c.store)+".dev", true)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	home, err := openDir(root, "home", false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(home)
	fd, err := unix.Openat(home, "MEMORY.md", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "MEMORY.md")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return nil, errUnusable
	}
	return io.ReadAll(io.LimitReader(f, notesLimit+1))
}

// openDir opens the directory name in dir without following a link. A
// private one must belong to this user with no access for others.
func openDir(dir int, name string, private bool) (int, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if private && (unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0) {
		unix.Close(fd)
		return -1, errUnusable
	}
	return fd, nil
}
