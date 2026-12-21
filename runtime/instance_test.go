package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/agent"
)

// Master wrote these values at 3da98de, before runner became instance.
// An instance ID, an approval key and the inbox and board file names are
// stored, or hashed into what is stored, so none moves with the rename.
// pinnedActor is the builder Actor as master encoded it, the form approval
// keys still hash. pinnedRegistry is a registry master saved and could
// load: the builder Actor and its reviewer on their connections, one
// finished Process of its instance and an approval it remembered, whose
// key is pinnedStored. The workspace key is pinned in internal/driver.
const (
	pinnedInstance        = "f4110d802b0b97a11c7265e04ec6376f0a41a93f729fc8573634df909bebef90"
	pinnedBinding         = "6f72716a3bfcbe8438736d14f4bf5f7319d777b0cc1450ac01146311cf7c905d"
	pinnedApproval        = "7c584b89b2724ceff3d078d9ae056ee7b48b79a036f22f39c32b21c9d3d49889"
	pinnedAccountApproval = "e5e0643aed7f5cdaa7edc97f352c82afc77e19176b4bce7a4d06afe070938279"
	pinnedInbox           = "inbox-bc8752d94083d7178b98711e675436f9519c7251ba019e4d16c2865551311935.json"
	pinnedBoard           = "board-ca8fb3de93b2665f67912881518bb812f5d462fa2d136fe9470e2eed09076e7e.json"
	pinnedStored          = "a8d017755feedfe610b1d0fb91e4d22e262143b2904a70af75cb26098126092a"
	pinnedActor           = `{"runner_instances":true,"identity":"team","role":"builder","networks":["team"],"agent":{"version":1,"driver":"docker-agent","model":"openai/gpt-5","permissions":["mcp.call"],"mcp":{"manager":["shell","request"]}}}`
	pinnedRegistry        = `{"revision":1,"roles":{"builder":{"brief":"Build.","permissions":["mcp.call"]},"reviewer":{"brief":"Review."}},"identities":{"team":{}},"assignments":{"team":["builder","reviewer"]},"networks":{"team":{"services":["manager"]}},"actors":{"builder":{"runner_instances":true,"identity":"team","role":"builder","connection":"work","networks":["team"],"agent":{"version":1,"driver":"docker-agent","model":"openai/gpt-5","permissions":["mcp.call"],"mcp":{"manager":["shell","request"]}}},"reviewer":{"identity":"team","role":"reviewer","connection":"review","networks":["team"],"agent":{"version":1,"driver":"docker-agent","model":"openai/gpt-5"}}},"processes":[{"runner_id":"f4110d802b0b97a11c7265e04ec6376f0a41a93f729fc8573634df909bebef90","project":"app","permissions":[{"runner_id":"f4110d802b0b97a11c7265e04ec6376f0a41a93f729fc8573634df909bebef90","id":"BBBBBBBBBBBBBBBBBBBBBBBBBB","process":"AAAAAAAAAAAAAAAAAAAAAAAAAA","request_id":"build","actor":"builder","target":"reviewer","tool":"manager.send","reason":"ask","state":"approved","scope":"always","created":"2026-12-15T09:00:00Z","decided":"2026-12-15T09:00:00Z","binding":"a8d017755feedfe610b1d0fb91e4d22e262143b2904a70af75cb26098126092a"}],"id":"AAAAAAAAAAAAAAAAAAAAAAAAAA","actor":"builder","revision":1,"status":"succeeded","started":"2026-12-15T09:00:00Z","ended":"2026-12-15T09:00:00Z","definition":{"runner_instances":true,"identity":"team","role":"builder","connection":"work","networks":["team"],"agent":{"version":1,"driver":"docker-agent","model":"openai/gpt-5","permissions":["mcp.call"],"mcp":{"manager":["shell","request"]}}},"brief":"Build.","access":{"mcp":{"manager":["shell","request"]},"networks":["team"]},"request_id":"build"}]}`
)

// The rename moves no stored ID, approval key or queue: each still equals
// what master derived from the same Actor, project and workspace.
// Verifies: S1.20.2.
func TestInstanceKeysPinned(t *testing.T) {
	work := workspaceID(strings.Repeat("a", 64))
	r := Registry{Team: agent.NewTeam()}
	r.Roles["builder"] = agent.Role{Brief: "Build.", Permissions: []string{"mcp.call"}}
	r.Roles["reviewer"] = agent.Role{Brief: "Review."}
	r.Identities["team"] = struct{}{}
	r.Assignments["team"] = []string{"builder", "reviewer"}
	r.Networks["team"] = agent.Network{Services: []string{"manager"}}
	r.Actors["builder"] = agent.Actor{Identity: "team", Role: "builder", Instances: true, Networks: []string{"team"},
		Agent: agent.Agentfile{Version: 1, Driver: "docker-agent", Model: "openai/gpt-5", Permissions: []string{"mcp.call"}, MCP: map[string][]string{"manager": {"shell", "request"}}}}
	r.Actors["reviewer"] = agent.Actor{Identity: "team", Role: "reviewer", Networks: []string{"team"},
		Agent: agent.Agentfile{Version: 1, Driver: "docker-agent", Model: "openai/gpt-5"}}
	id := taskRequest{Project: "app", WorkspaceID: work}.instanceID("builder", r.Actors["builder"])
	if id != pinnedInstance {
		t.Fatal("instance ID moved", id)
	}
	if data, err := json.Marshal(r.Actors["builder"].Bound()); err != nil || string(data) != pinnedActor {
		t.Fatal("approval keys hash another form of the Actor", string(data), err)
	}
	binding := r.binding("builder", "reviewer")
	p := Process{InstanceID: id}
	if binding != pinnedBinding || p.bindInstance(binding) != pinnedApproval {
		t.Fatal("approval key moved", binding, p.bindInstance(binding))
	}
	p.AccountBinding = "login"
	if got := p.bindInstance(binding); got != pinnedAccountApproval {
		t.Fatal("approval key of an account moved", got)
	}
	box := (&Inbox{name: "builder", binding: "queue", networks: "team"}).mailbox("app", work.scope())
	if box.file != pinnedInbox || box.board != pinnedBoard {
		t.Fatal("inbox queue or board moved", box.file, box.board)
	}
}

// A registry an earlier build wrote, with runner_id and runner_instances,
// loads with the same instance, Actor and remembered approval, and is
// written back with instance_id and instances.
// Verifies: S1.20.2.
func TestEarlierRegistry(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "registry.json"), []byte(pinnedRegistry), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := (&Host{home: home}).read()
	if err != nil {
		t.Fatal(err)
	}
	p := &r.Processes[0]
	if !r.Actors["builder"].Instances || !p.Definition.Instances || p.InstanceID != pinnedInstance || p.Permissions[0].InstanceID != pinnedInstance {
		t.Fatal("lost the instance", r.Actors["builder"], p.InstanceID, p.Permissions[0].InstanceID)
	}
	if got := p.bindInstance(r.binding("builder", "reviewer")); got != pinnedStored || p.Permissions[0].Binding != pinnedStored {
		t.Fatal("the remembered approval no longer matches", got)
	}
	data, err := json.Marshal(r)
	if err != nil || strings.Count(string(data), `"instance_id":"`+pinnedInstance+`"`) != 2 ||
		strings.Count(string(data), `"instances":true`) != 2 || strings.Contains(string(data), "runner") {
		t.Fatal("written back with the earlier names", string(data), err)
	}
}
