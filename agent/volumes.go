package agent

import (
	"errors"
	"manager/internal/volume"
	"slices"
	"strings"
)

// ValidateVolumes checks the Agentfile targets and all attachments together.
// An empty declared target is available for attachment during a model turn.
// Satisfies: F1.17.
func (a Actor) ValidateVolumes(mounts []string) error {
	read := slices.Contains(a.Agent.MCP["manager"], "read")
	if !read && slices.Contains(a.Agent.MCP["manager"], "workspace") {
		return errors.New("manager.workspace requires manager.read and a volume target")
	}
	if read != (len(a.Agent.Volumes) > 0) || read && !a.Agent.ModelTask() {
		return errors.New("volumes require a Codex or Claude Agentfile with manager.read and declared targets")
	}
	for i, target := range a.Agent.Volumes {
		if !volume.ValidPath(target) {
			return errors.New("invalid volume target")
		}
		for _, prev := range a.Agent.Volumes[:i] {
			if strings.HasPrefix(target+"/", prev+"/") || strings.HasPrefix(prev+"/", target+"/") {
				return errors.New("overlapping volume targets")
			}
		}
	}
	seen := map[string]bool{}
	for _, spec := range mounts {
		_, target, ok := volume.Parse(spec)
		if !ok || seen[target] || !slices.Contains(a.Agent.Volumes, target) {
			return errors.New("use NAME:/declared/target:ro once per Agentfile volume")
		}
		seen[target] = true
	}
	return nil
}
