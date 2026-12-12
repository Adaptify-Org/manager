// Package project resolves a stable local registry for each team.
// Satisfies: F2.2, F2.7, F2.13.
package project

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var validName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$")

// Project identifies the selected team and its private state directory.
type Project struct {
	ID    string
	Name  string
	Dir   string
	Label string
}

// CheckHome protects both the project directory and its parent from
// substitution by another user. A symbolic link is never a private home.
func CheckHome(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%s must be a private directory owned by the current user (mode 0700)", dir)
	}
	return nil
}

// Kind distinguishes a named project from a directory with a similar
// label, without storing the operator's working directory.
func (p Project) Kind() string {
	if p.ID == "legacy" {
		return "legacy"
	}
	if p.ID == p.Name {
		return "unknown"
	}
	if p.ID == digest("named:"+p.Name) {
		return "named"
	}
	return "directory"
}

func digest(key string) string {
	hash := sha256.Sum256([]byte(key))
	return fmt.Sprintf("p-%x", hash[:8])
}

// Resolve uses the canonical directory of the entry file unless a name
// explicitly joins several folders. The digest keeps socket paths short.
func Resolve(home, file, name string) (Project, error) {
	base, err := filepath.Abs(home)
	if err != nil {
		return Project{}, err
	}
	if err := CheckHome(base); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Project{}, err
	}
	var key string
	if name != "" {
		if !validName.MatchString(name) {
			return Project{}, fmt.Errorf("invalid project name %q", name)
		}
		key = "named:" + name
	} else {
		abs, err := filepath.Abs(file)
		if err != nil {
			return Project{}, err
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
		if err != nil {
			return Project{}, err
		}
		name = filepath.Base(dir)
		key = "directory:" + dir
	}
	id := digest(key)
	p := Project{ID: id, Name: name, Dir: filepath.Join(base, id)}
	if CheckHome(p.Dir) == nil {
		p.Label = readLabel(p.Dir)
	}
	return p, nil
}
