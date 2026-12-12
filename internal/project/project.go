// Package project resolves a stable local registry for each team.
// Satisfies: F2.2.
package project

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"regexp"
)

var validName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$")

// Project identifies the selected team and its private state directory.
type Project struct {
	Name string
	Dir  string
}

// Resolve uses the canonical directory of the entry file unless a name
// explicitly joins several folders. The digest keeps socket paths short.
func Resolve(home, file, name string) (Project, error) {
	base, err := filepath.Abs(home)
	if err != nil {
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
	hash := sha256.Sum256([]byte(key))
	return Project{Name: name, Dir: filepath.Join(base, fmt.Sprintf("p-%x", hash[:8]))}, nil
}
