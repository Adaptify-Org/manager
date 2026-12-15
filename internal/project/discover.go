package project

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var projectID = regexp.MustCompile("^p-[0-9a-f]{16}$")

// HomeOf names the Manager home that holds the project folder dir: the
// folder above a scoped project, or dir itself for the original unscoped
// registry.
func HomeOf(dir string) string {
	if projectID.MatchString(filepath.Base(dir)) {
		return filepath.Dir(dir)
	}
	return dir
}

// RememberName caches just the display name when opening a writable project.
// A missing label is harmless. It never selects a registry or gates a stop.
func (p Project) RememberName() {
	if !projectID.MatchString(p.ID) {
		return // original unscoped home
	}
	f, err := os.OpenFile(filepath.Join(p.Dir, "project.name"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		defer f.Close()
		f.WriteString(p.Name)
	}
}

// A pre-upgrade registry has only its digest. Never follow a label symlink
// or print control characters from a directory name in the operator's terminal.
func displayName(dir, id string) string {
	f, err := os.OpenFile(filepath.Join(dir, "project.name"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return id
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return id
	}
	data, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil || len(data) == 0 || len(data) >= 256 || !utf8.Valid(data) {
		return id
	}
	for _, r := range string(data) {
		if !unicode.IsPrint(r) {
			return id
		}
	}
	return string(data)
}

// Discover returns only private project directories directly under this
// home, plus its original unscoped registry. It never creates state.
func Discover(home string) ([]Project, error) {
	if err := CheckHome(home); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil, err
	}
	projects := []Project{{ID: "legacy", Name: "legacy", Dir: home}}
	var problems error
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !projectID.MatchString(id) {
			continue
		}
		dir := filepath.Join(home, id)
		if err := CheckHome(dir); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				problems = errors.Join(problems, err)
			}
			continue
		}
		projects = append(projects, Project{ID: id, Name: displayName(dir, id), Dir: dir, Label: readLabel(dir)})
	}
	slices.SortFunc(projects, func(a, b Project) int {
		return cmp.Or(cmp.Compare(a.Display(), b.Display()), cmp.Compare(a.ID, b.ID))
	})
	return projects, problems
}
