package runtime

import (
	"slices"
	"strings"
	"testing"
)

// A copy's candidates are those that succeeded reviews recorded for changes
// captured by a task of the same runner, project and Actor, newest first.
// Another runner, project or Actor, a review that failed or recorded none,
// an unknown source and an instance without a runner give none.
// Verifies: S1.21.4.
func TestMergedCandidates(t *testing.T) {
	runner, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	source := func(id, actor, project, runner string) Process {
		return Process{ID: id, Actor: actor, Project: project, RunnerID: runner, Status: "succeeded", Handoff: &handoff{ChangeID: strings.Repeat("c", 64)}}
	}
	review := func(id, from, candidate, status string) Process {
		return Process{ID: id, Actor: "builder", Project: "app", RunnerID: other, Status: status, Handoff: &handoff{Source: from, Candidate: candidate}}
	}
	k := func(digit string) string { return strings.Repeat(digit, 40) }
	r := Registry{Processes: []Process{
		source("S1", "builder", "app", runner), review("R1", "S1", k("1"), "succeeded"),
		source("S2", "builder", "other", runner), review("R2", "S2", k("2"), "succeeded"),
		source("S3", "reviewer", "app", runner), review("R3", "S3", k("3"), "succeeded"),
		source("S4", "builder", "app", other), review("R4", "S4", k("4"), "succeeded"),
		review("R5", "S1", k("5"), "failed"),
		review("R6", "S1", "", "succeeded"),
		review("R7", "missing", k("7"), "succeeded"),
		source("S8", "builder", "app", runner), review("R8", "S8", k("8"), "succeeded"),
	}}
	p := Process{Actor: "builder", Project: "app", RunnerID: runner}
	if got := r.merged(p); !slices.Equal(got, []string{k("8"), k("1")}) {
		t.Fatal(got)
	}
	p.RunnerID = ""
	if got := r.merged(p); got != nil {
		t.Fatal(got)
	}
}
