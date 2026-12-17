package driver

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"

	"manager/agent"
	"manager/internal/shell"
	"manager/internal/volume"
)

// TerminalAccess exposes capabilities without disclosing host paths.
// Satisfies: S1.19.2.
type TerminalAccess struct {
	Memory  string `json:"memory,omitempty"`
	Live    bool   `json:"live"`
	Network bool   `json:"network"`
}

type terminalProfile struct {
	shell.Terminal `yaml:",inline"`
	Volumes        map[string]shell.Attachment `yaml:"volumes,omitempty" json:",omitempty"`
}

func (t terminalProfile) Valid() bool {
	if !t.Terminal.Valid() || len(t.Volumes) > 16 {
		return false
	}
	for name, extra := range t.Volumes {
		if !volume.ValidName(name) || !extra.Valid(t.Terminal) {
			return false
		}
	}
	return true
}

func terminalScope(grant terminalProfile) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(grant.Workspace)))
}

// TerminalBinding pins a grant before dispatch. A profile added midway
// through a turn must never give its running Process additional access.
func (t *Task) TerminalBinding(project, scope string, shellGranted bool) (string, bool) {
	if shellGranted && t.profile.native() {
		key := t.Binding()
		return key, key != "" && scope != "" && t.profile.Development[project].Root != ""
	}
	grant, ok := t.profile.Terminals[project]
	if !ok {
		return "", true
	}
	key := t.Binding()
	return key, key != "" && terminalScope(grant) == scope
}

// Terminals describes the private profiles available to this Actor.
func Terminals(home, name string, a agent.Actor, access agent.Access) map[string]TerminalAccess {
	if !slices.Contains(access.MCP["manager"], "shell") {
		return nil
	}
	c, err := load(home, name, a)
	if err != nil {
		return nil
	}
	out := make(map[string]TerminalAccess)
	for project, grant := range c.Terminals {
		out[project] = TerminalAccess{Live: grant.Root != "", Network: grant.Network, Memory: grant.Memory}
	}
	return out
}

// OperatorTerminal resolves only a preapproved terminal.
func OperatorTerminal(home, name, project string, a agent.Actor, access agent.Access) (shell.Config, bool) {
	if !slices.Contains(access.MCP["manager"], "shell") {
		return shell.Config{}, false
	}
	c, err := load(home, name, a)
	grant, ok := c.Terminals[project]
	if err != nil || !ok {
		return shell.Config{}, false
	}
	config, ok := Shell(home, name, project, terminalScope(grant), a)
	return config, ok && config.Terminal == grant.Terminal
}

// TerminalVolumes returns only the named choices approved for this exact
// profile. These names grant no access by themselves.
// Satisfies: S1.19.3.
func TerminalVolumes(home, name, project, key string, a agent.Actor) map[string]shell.Attachment {
	if key == "" {
		return nil
	}
	c, err := load(home, name, a)
	if err != nil || c.binding() != key {
		return nil
	}
	return c.Terminals[project].Volumes
}

// VolumeChoices reports aliases and the maximum requestable modes for MCP.
func VolumeChoices(volumes map[string]shell.Attachment) string {
	var out []string
	for _, alias := range slices.Sorted(maps.Keys(volumes)) {
		mode := "ro"
		if volumes[alias].Mode == "rw" {
			mode = "rw"
		}
		out = append(out, alias+":"+mode)
	}
	return strings.Join(out, ", ")
}
