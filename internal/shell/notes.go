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

	"manager/internal/project"
)

// notesLimit leaves room in the shell's 16 KiB command limit to rewrite
// everything shown in one command, and keeps each run's start small.
const notesLimit = 8 << 10

// The model sees one of these instead of notes it cannot be shown, so it
// never mistakes notes it was not shown for no notes and overwrites them.
const (
	notesCut    = "[Manager cut MEMORY.md here to stay within 8 KiB. Keep the file shorter.]"
	notesNone   = "[No notes yet: the last save holds no /work/MEMORY.md.]"
	notesHidden = "[Manager could not show /work/MEMORY.md. Read it with the shell before writing it.]"
)

// Notebook reports whether runs start on notes from this workspace and may
// carry on from them: a persistent workspace that is neither a development
// shell nor a review copy.
func (c Config) Notebook() bool {
	return c.Persist && c.Checkout == (Checkout{}) && !c.review && filepath.IsAbs(c.store)
}

// HasNotes reports whether the last save holds notes a fresh run can start
// from: a readable MEMORY.md at its root with more than white space.
func (c Config) HasNotes() bool {
	notes, ok := c.Notes()
	return ok && notes != notesNone && notes != notesHidden && strings.TrimSpace(notes) != ""
}

// Notes reads the Actor's notes, the regular file MEMORY.md at the root of
// the last save, on the host with no container and nothing written. It is
// not ok without a persistent, non-development workspace. No save or no
// MEMORY.md in it says there are no notes yet. A damaged or unusable save, a
// link, device or directory named MEMORY.md, or text that is not UTF-8 says
// the notes could not be shown.
func (c Config) Notes() (string, bool) {
	if !c.Notebook() {
		return "", false
	}
	err := project.CheckHome(filepath.Dir(c.store))
	var f *os.File
	var n int64
	if err == nil {
		f, n, err = c.snapshot()
	}
	if errors.Is(err, os.ErrNotExist) {
		return notesNone, true
	}
	if err != nil {
		return notesHidden, true
	}
	defer f.Close()
	var data []byte
	shown := notesNone
	archive := tar.NewReader(io.NewSectionReader(f, 0, n))
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return notesHidden, true
		}
		if strings.TrimPrefix(strings.TrimSuffix(h.Name, "/"), "./") != "MEMORY.md" {
			continue
		}
		// Extraction keeps the last entry for a path. Never follow a link.
		shown = notesHidden
		if h.Typeflag == tar.TypeReg {
			if data, err = io.ReadAll(io.LimitReader(archive, notesLimit+1)); err != nil {
				return notesHidden, true
			}
			shown = ""
		}
	}
	if shown != "" {
		return shown, true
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
