package agent

import (
	"encoding/json"
	"errors"

	"go.yaml.in/yaml/v3"
)

// Connections preserves the original single-name format and the order of
// explicit alternatives in Compose, process snapshots and saved registries.
type Connections []string

func (c *Connections) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
		*c = Connections{n.Value}
		return nil
	}
	if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return errors.New("connection needs a name or ordered list of names")
	}
	for _, v := range n.Content {
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
			return errors.New("expected a connection name")
		}
		*c = append(*c, v.Value)
	}
	return nil
}

func (c Connections) MarshalJSON() ([]byte, error) {
	if len(c) == 1 {
		return json.Marshal(c[0])
	}
	return json.Marshal([]string(c))
}

func (c *Connections) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var name string
		if err := json.Unmarshal(b, &name); err != nil {
			return err
		}
		*c = Connections{name}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(c))
}

func (c Connections) validate(driver string) error {
	if driver == "echo" || driver == "mcp" {
		if len(c) != 0 {
			return errors.New(driver + " cannot use a connection")
		}
		return nil
	}
	if len(c) == 0 || (driver == "cortexos" && len(c) != 1) {
		return errors.New("expected a named connection, only Codex and Claude accept alternatives")
	}
	seen := map[string]bool{}
	for _, name := range c {
		if !namePattern.MatchString(name) || seen[name] {
			return errors.New("expected distinct connection names")
		}
		seen[name] = true
	}
	return nil
}
