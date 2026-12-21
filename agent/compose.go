// Package agent defines Actors and resolves Compose files into validated teams.
// Satisfies: F1.1, F2.1.
package agent

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Compose combines persistent definitions with a list of Actors to start.
type Compose struct {
	Version int      `yaml:"version" json:"version"`
	Include []string `yaml:"include" json:"-"`
	Team    `yaml:",inline"`
	Start   []string `yaml:"start" json:"start"`
}

// Select resolves explicit Actor names or the default starts without
// changing the team. An unknown name invalidates the entire request.
func (c Compose) Select(requested []string) ([]string, error) {
	if len(requested) == 0 {
		requested = c.Start
	}
	seen := make(map[string]bool, len(requested))
	var selected []string
	for _, name := range requested {
		if _, ok := c.Actors[name]; !ok {
			return nil, fmt.Errorf("unknown actor %q", name)
		}
		if !seen[name] {
			selected = append(selected, name)
			seen[name] = true
		}
	}
	return selected, nil
}

func readYAML(root *os.Root, path string, out any) error {
	info, err := root.Stat(path)
	if err != nil {
		return err
	}
	// Manager reads a project file whole; 1 MiB is far above any real one
	// and keeps a wrong path, such as a log, from filling memory.
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return fmt.Errorf("%s must be a regular file up to 1 MiB", path)
	}
	f, err := root.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := yaml.NewDecoder(io.LimitReader(f, 1<<20))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		// An Actor key earlier builds read is refused like any unknown
		// field; the refusal names its new name so the file can be fixed.
		if strings.Contains(err.Error(), "field runner_instances not found") {
			return fmt.Errorf("%s: %w; runner_instances is now instances", path, err)
		}
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("%s: expected one YAML document", path)
	}
	return nil
}

func add[V any](dst, src map[string]V, kind string) error {
	for name, value := range src {
		if old, ok := dst[name]; ok && !reflect.DeepEqual(old, value) {
			return fmt.Errorf("conflicting %s %q", kind, name)
		}
		dst[name] = value
	}
	return nil
}

func union(a, b []string) []string {
	for _, name := range b {
		if !slices.Contains(a, name) {
			a = append(a, name)
		}
	}
	return a
}

func (c *Compose) merge(other Compose) error {
	if other.Limits != nil {
		if c.Limits != nil && !reflect.DeepEqual(c.Limits, other.Limits) {
			return errors.New("conflicting project limits")
		}
		c.Limits = other.Limits
	}
	if err := add(c.Roles, other.Roles, "role"); err != nil {
		return err
	}
	if err := add(c.Networks, other.Networks, "network"); err != nil {
		return err
	}
	if err := add(c.Actors, other.Actors, "actor"); err != nil {
		return err
	}
	maps.Copy(c.Identities, other.Identities)
	for id, roles := range other.Assignments {
		c.Assignments[id] = union(c.Assignments[id], roles)
	}
	c.Start = union(c.Start, other.Start)
	return nil
}

// Load reads an include graph rooted at the entry file's directory. Resolve
// relative names at their declaring file and read shared definitions once.
// Validate the whole graph before touching a registry.
func Load(path string) (Compose, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return Compose{}, err
	}
	defer root.Close()
	result := Compose{Version: 1, Team: NewTeam()}
	seen := map[string]bool{}
	agents := map[string]Agentfile{}
	var visit func(string) error
	visit = func(file string) error {
		if done, ok := seen[file]; ok {
			if !done {
				return fmt.Errorf("include cycle at %s", file)
			}
			return nil
		}
		// Includes may branch; 128 files is far above a real project and
		// ends a generated chain that never repeats a file.
		if len(seen) >= 128 {
			return errors.New("too many Compose files")
		}
		seen[file] = false
		var c Compose
		if err := readYAML(root, file, &c); err != nil {
			return err
		}
		if c.Version != 1 {
			return fmt.Errorf("%s: expected version 1", file)
		}
		resolve := func(ref string) (string, error) {
			if ref == "" || filepath.IsAbs(ref) {
				return "", fmt.Errorf("%s: expected relative path, got %q", file, ref)
			}
			return filepath.Join(filepath.Dir(file), ref), nil
		}
		for _, ref := range c.Include {
			child, err := resolve(ref)
			if err != nil {
				return err
			}
			if err := visit(child); err != nil {
				return fmt.Errorf("%s includes %w", file, err)
			}
		}
		for name, a := range c.Actors {
			if (a.Driver == "") == (a.Agentfile == "") {
				return fmt.Errorf("%s: actor %q needs exactly one of agentfile or driver", file, name)
			}
			if a.Agentfile != "" {
				p, err := resolve(a.Agentfile)
				if err != nil {
					return err
				}
				def, ok := agents[p]
				if !ok {
					if err := readYAML(root, p, &def); err != nil {
						return err
					}
					agents[p] = def
				}
				a.Agentfile, a.Agent = p, def
			} else {
				a.Agent = Agentfile{Version: 1, Driver: a.Driver}
			}
			c.Actors[name] = a
		}
		if err := result.merge(c); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		seen[file] = true
		return nil
	}
	if err := visit(filepath.Base(path)); err != nil {
		return Compose{}, err
	}
	return result, result.Validate()
}
