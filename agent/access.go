package agent

import (
	"errors"
	"slices"
	"strings"

	"manager/internal/services"
)

// Access includes only capabilities available at launch. A network grants
// visibility. Both the Role and the Agentfile must also allow the operation.
// Satisfies: F1.4.
type Access struct {
	Skills   map[string]string   `json:"skills,omitempty"`
	MCP      map[string][]string `json:"mcp,omitempty"`
	Networks []string            `json:"networks,omitempty"`
}

// AccessFor resolves an Actor's effective skills and tools.
func (t Team) AccessFor(name string) Access {
	a := t.Actors[name]
	var access Access
	allowed := func(p string) bool {
		return slices.Contains(t.Roles[a.Role].Permissions, p) && slices.Contains(a.Agent.Permissions, p)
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
					if svc == "manager" {
						access.Networks = union(access.Networks, []string{network})
					}
				}
			}
		}
	}
	return access
}

// CallTool checks the Process's effective grant before contacting its service.
func (a Access) CallTool(name, input string) (string, error) {
	service, tool, ok := strings.Cut(name, ".")
	if !ok || !slices.Contains(a.MCP[service], tool) {
		return "", errors.New("MCP tool unavailable to this Process")
	}
	return services.Call(service, tool, input)
}
