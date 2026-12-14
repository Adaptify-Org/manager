package shell

import (
	"archive/tar"
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"manager/internal/project"
)

// notesLimit leaves room in the shell's 16 KiB command limit to rewrite
// everything shown in one command, and keeps each run's start small.
const notesLimit = 8 << 10

const (
	notesCut  = "[Manager cut MEMORY.md here to stay within 8 KiB. Keep the file shorter.]"
	notesText = "[Manager left out MEMORY.md: it is not UTF-8 text.]"
)

// Notes reads the Actor's notes, the regular file MEMORY.md at the root of
// the last save, on the host with no container and nothing written. It is
// not ok without a persistent, non-development workspace. A missing, damaged
// or unusable save gives no notes.
func (c Config) Notes() (string, bool) {
	if !c.Persist || c.Checkout != (Checkout{}) || c.review || !filepath.IsAbs(c.store) {
		return "", false
	}
	if project.CheckHome(filepath.Dir(c.store)) != nil {
		return "", true
	}
	f, n, err := c.snapshot()
	if err != nil {
		return "", true
	}
	defer f.Close()
	var data []byte
	archive := tar.NewReader(io.NewSectionReader(f, 0, n))
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", true
		}
		if strings.TrimPrefix(strings.TrimSuffix(h.Name, "/"), "./") != "MEMORY.md" {
			continue
		}
		// Extraction keeps the last entry for a path. Links, devices and
		// directories under that name give no notes.
		data = nil
		if h.Typeflag == tar.TypeReg {
			if data, err = io.ReadAll(io.LimitReader(archive, notesLimit+1)); err != nil {
				return "", true
			}
		}
	}
	if len(data) > notesLimit {
		data = data[:bytes.LastIndexByte(data[:notesLimit-len(notesCut)], '\n')+1]
		data = append(data, notesCut...)
	}
	if !utf8.Valid(data) {
		return notesText, true
	}
	return string(data), true
}
