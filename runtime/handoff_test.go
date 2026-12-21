package runtime

import (
	"slices"
	"strings"
	"testing"

	"manager/agent"
)

// A copy's candidates are those that succeeded reviews recorded for changes
// captured by a task of the same instance, project and Actor, newest first.
// Another instance, project or Actor, a review that failed or recorded none,
// an unknown source and a Process without an instance ID give none.
// Verifies: S1.21.4.
func TestMergedCandidates(t *testing.T) {
	instance, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	source := func(id, actor, project, instance string) Process {
		return Process{ID: id, Actor: actor, Project: project, InstanceID: instance, Status: "succeeded", Handoff: &handoff{ChangeID: strings.Repeat("c", 64)}}
	}
	review := func(id, from, candidate, status string) Process {
		return Process{ID: id, Actor: "builder", Project: "app", InstanceID: other, Status: status, Handoff: &handoff{Source: from, Candidate: candidate}}
	}
	k := func(digit string) string { return strings.Repeat(digit, 40) }
	r := Registry{Processes: []Process{
		source("S1", "builder", "app", instance), review("R1", "S1", k("1"), "succeeded"),
		source("S2", "builder", "other", instance), review("R2", "S2", k("2"), "succeeded"),
		source("S3", "reviewer", "app", instance), review("R3", "S3", k("3"), "succeeded"),
		source("S4", "builder", "app", other), review("R4", "S4", k("4"), "succeeded"),
		review("R5", "S1", k("5"), "failed"),
		review("R6", "S1", "", "succeeded"),
		review("R7", "missing", k("7"), "succeeded"),
		source("S8", "builder", "app", instance), review("R8", "S8", k("8"), "succeeded"),
	}}
	p := Process{Actor: "builder", Project: "app", InstanceID: instance}
	if got := r.merged(p); !slices.Equal(got, []string{k("8"), k("1")}) {
		t.Fatal(got)
	}
	p.InstanceID = ""
	if got := r.merged(p); got != nil {
		t.Fatal(got)
	}
}

// A reply to a message is a review source only for a send of its own
// sender that names its change, at the reply's own instance; an
// application's review that names the reply stays refused as before, and
// so does another sender's.
// Verifies: S1.21.1, F1.11.
func TestReplySource(t *testing.T) {
	change, instance := strings.Repeat("c", 64), strings.Repeat("1", 64)
	coder := agent.Actor{Identity: "operator", Role: "coder", Agent: agent.Agentfile{Driver: "docker-agent"}}
	r := Registry{Revision: 2, Processes: []Process{{
		ID: "AAAAAAAAAAAAAAAAAAAAAAAAAA", Actor: "coder", From: "lead", Status: "succeeded", Revision: 2, Project: "app", InstanceID: instance,
		Handoff: &handoff{Binding: "b", ChangeID: change, Opened: true},
	}}}
	r.Actors = map[string]agent.Actor{"coder": coder, "reviewer": coder}
	for _, c := range []struct {
		sender, workspace string
		found             bool
	}{{"lead", instance, true}, {"", instance, false}, {"other", instance, false}, {"lead", strings.Repeat("2", 64), false}} {
		q := taskRequest{Project: "app", Review: &review{ProcessID: "AAAAAAAAAAAAAAAAAAAAAAAAAA", WorkspaceID: workspaceID(c.workspace), ChangeID: change, sender: c.sender}}
		if got := q.source(r, "reviewer"); (got != nil) != c.found {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
