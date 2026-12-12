// Package agent resolves declarative teams and runs local Actors.
// Satisfies: F1.1.
package agent

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// examples/team/Agentfile defines one reusable agent without a deployment or an Identity.
type examples/team/Agentfile struct {
	Version     int                 `yaml:"version" json:"version"`
	Driver      string              `yaml:"driver" json:"driver"`
	Skills      map[string]string   `yaml:"skills" json:"skills,omitempty"`
	Permissions []string            `yaml:"permissions" json:"permissions,omitempty"`
	MCP         map[string][]string `yaml:"mcp" json:"mcp,omitempty"`
}

type Role struct {
	Brief       string   `yaml:"brief" json:"brief"`
	Permissions []string `yaml:"permissions" json:"permissions,omitempty"`
}

type Network struct {
	Services []string `yaml:"services" json:"services"`
}

type Actor struct {
	Identity  string    `yaml:"identity" json:"identity"`
	Role      string    `yaml:"role" json:"role"`
	examples/team/Agentfile string    `yaml:"agentfile" json:"agentfile,omitempty"`
	Driver    string    `yaml:"driver" json:"driver,omitempty"`
	Networks  []string  `yaml:"networks" json:"networks,omitempty"`
	Agent     examples/team/Agentfile `yaml:"-" json:"agent"`
}

// Team holds registrations only. Start is a request for this invocation.
type Team struct {
	Roles       map[string]Role     `yaml:"roles" json:"roles"`
	Identities  map[string]struct{} `yaml:"identities" json:"identities"`
	Assignments map[string][]string `yaml:"assignments" json:"assignments"`
	Networks    map[string]Network  `yaml:"networks" json:"networks"`
	Actors      map[string]Actor    `yaml:"actors" json:"actors"`
}

// NewTeam allocates an empty registry of definitions.
func NewTeam() Team {
	return Team{Roles: map[string]Role{}, Identities: map[string]struct{}{}, Assignments: map[string][]string{}, Networks: map[string]Network{}, Actors: map[string]Actor{}}
}

type Compose struct {
	Version int      `yaml:"version" json:"version"`
	Include []string `yaml:"include" json:"-"`
	Team    `yaml:",inline"`
	Start   []string `yaml:"start" json:"start"`
}

func readYAML(root *os.Root, path string, out any) error {
	info, err := root.Stat(path)
	if err != nil {
		return err
	}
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
		if !contains(a, name) {
			a = append(a, name)
		}
	}
	return a
}

func (c *Compose) merge(other Compose) error {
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
	agents := map[string]examples/team/Agentfile{}
	var visit func(string) error
	visit = func(file string) error {
		if done, ok := seen[file]; ok {
			if !done {
				return fmt.Errorf("include cycle at %s", file)
			}
			return nil
		}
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
				a.Agent = examples/team/Agentfile{Version: 1, Driver: a.Driver}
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

var namePattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$")

func contains(names []string, name string) bool { return slices.Contains(names, name) }
func checkNames[V any](kind string, names map[string]V) error {
	for name := range names {
		if !namePattern.MatchString(name) {
			return fmt.Errorf("invalid %s name %q", kind, name)
		}
	}
	return nil
}
func permissions(names []string) error {
	for _, p := range names {
		if p != "skills.read" && p != "mcp.call" {
			return fmt.Errorf("unsupported permission %q", p)
		}
	}
	return nil
}

func (a examples/team/Agentfile) validate() error {
	if a.Version != 1 || a.Driver != "echo" {
		return errors.New("expected examples/team/Agentfile version 1 and driver echo")
	}
	if err := permissions(a.Permissions); err != nil {
		return err
	}
	if err := checkNames("skill", a.Skills); err != nil {
		return err
	}
	for name, body := range a.Skills {
		if strings.TrimSpace(body) == "" {
			return fmt.Errorf("empty skill %q", name)
		}
	}
	for service, tools := range a.MCP {
		if providers[service] == nil || len(tools) == 0 {
			return fmt.Errorf("unknown or empty service %q", service)
		}
		for _, tool := range tools {
			if providers[service][tool] == nil {
				return fmt.Errorf("unknown tool %s.%s", service, tool)
			}
		}
	}
	return nil
}

// Validate checks a complete team including assignments and dormant Actors.
func (c Compose) Validate() error {
	if c.Version != 1 {
		return errors.New("expected Compose version 1")
	}
	for _, err := range []error{checkNames("role", c.Roles), checkNames("identity", c.Identities), checkNames("network", c.Networks), checkNames("actor", c.Actors)} {
		if err != nil {
			return err
		}
	}
	for name, role := range c.Roles {
		if strings.TrimSpace(role.Brief) == "" {
			return fmt.Errorf("role %q needs a brief", name)
		}
		if err := permissions(role.Permissions); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}
	}
	for id, roles := range c.Assignments {
		if _, ok := c.Identities[id]; !ok {
			return fmt.Errorf("unknown identity %q", id)
		}
		for _, role := range roles {
			if _, ok := c.Roles[role]; !ok {
				return fmt.Errorf("unknown role %q for %s", role, id)
			}
		}
	}
	for name, network := range c.Networks {
		for _, svc := range network.Services {
			if providers[svc] == nil {
				return fmt.Errorf("network %s: unknown host service %q", name, svc)
			}
		}
	}
	for name, a := range c.Actors {
		if !contains(c.Assignments[a.Identity], a.Role) {
			return fmt.Errorf("actor %s: %s is not assigned role %s", name, a.Identity, a.Role)
		}
		for _, network := range a.Networks {
			if _, ok := c.Networks[network]; !ok {
				return fmt.Errorf("actor %s: unknown network %q", name, network)
			}
		}
		if err := a.Agent.validate(); err != nil {
			return fmt.Errorf("actor %s: %w", name, err)
		}
	}
	for _, name := range c.Start {
		if _, ok := c.Actors[name]; !ok {
			return fmt.Errorf("cannot start unknown actor %q", name)
		}
	}
	return nil
}

// Access includes only capabilities available at launch. A network grants
// visibility. Both the Role and the examples/team/Agentfile must also allow the operation.
// Satisfies: F1.4.
type Access struct {
	Skills map[string]string   `json:"skills,omitempty"`
	MCP    map[string][]string `json:"mcp,omitempty"`
}

// AccessFor resolves an Actor's effective skills and tools.
func (t Team) AccessFor(name string) Access {
	a := t.Actors[name]
	var access Access
	allowed := func(p string) bool {
		return contains(t.Roles[a.Role].Permissions, p) && contains(a.Agent.Permissions, p)
	}
	if allowed("skills.read") {
		access.Skills = a.Agent.Skills
	}
	if allowed("mcp.call") {
		for _, network := range a.Networks {
			for _, svc := range t.Networks[network].Services {
				if tools := a.Agent.MCP[svc]; len(tools) > 0 {
					if access.MCP == nil {
						access.MCP = map[string][]string{}
					}
					access.MCP[svc] = tools
				}
			}
		}
	}
	return access
}
