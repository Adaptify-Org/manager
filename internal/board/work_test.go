package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func wantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func saveBoard(t *testing.T, s *State) string {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "board.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReviseGoal(t *testing.T) {
	s := &State{Claims: []Mark{
		{Kind: "claim", Scope: ".", Actor: "wide", ProcessID: "one", InstanceID: "r"},
		{Kind: "claim", Scope: "api", Actor: "narrow", ProcessID: "two"},
	}}
	g0, err := s.Publish("two", Input{Goal: &Proposal{Text: "Fix retries"}})
	if err != nil || g0.GoalRevision != 1 {
		t.Fatal(g0, err)
	}
	id := g0.GoalID
	_, err = s.ReviseGoal("missing", 1, "x")
	wantErr(t, err, "goal_not_found")
	_, err = s.ReviseGoal(id, 1, "a\nb")
	wantErr(t, err, "invalid_mark")
	_, err = s.ReviseGoal(id, 2, "Fix retries and backoff")
	wantErr(t, err, "stale_revision")
	seq := s.Sequence
	if same, err := s.ReviseGoal(id, 1, "Fix retries"); err != nil || same != g0 || s.Sequence != seq || len(s.goal(id).Prior) != 0 {
		t.Fatal("same intent changed the goal", same, err)
	}
	other, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Same as another"})
	_, err = s.ReviseGoal(id, 1, other.Text)
	wantErr(t, err, "goal_conflict")

	r2, err := s.ReviseGoal(id, 1, "Fix retries and backoff")
	if err != nil || r2.GoalRevision != 2 || r2.Actor != operator || r2.Scope != g0.Scope || r2.Parent != g0.Parent || r2.Kind != "goal" || r2.GoalID != id {
		t.Fatal(r2, err)
	}
	g := s.goal(id)
	if g.Mark != r2 || len(g.Prior) != 1 || g.Prior[0] != g0 || g.Prior[0].Actor != "narrow" {
		t.Fatal("history lost", g)
	}
	if last := s.Changes[len(s.Changes)-1]; last.Kind != "revise" || last.GoalRevision != 2 || last.Text != r2.Text {
		t.Fatal(last)
	}
	_, err = s.ReviseGoal(id, 1, "Late writer")
	wantErr(t, err, "stale_revision")

	take, err := s.Publish("one", Input{Take: &id})
	if err != nil || take.GoalRevision != 2 || take.Scope != "api" {
		t.Fatal(take, err)
	}
	_, err = s.ReviseGoal(id, 2, "While held")
	wantErr(t, err, "goal_busy")
	child, err := s.Publish("one", Input{Goal: &Proposal{Text: "Sub task"}})
	if err != nil || child.GoalID == id || child.GoalRevision != 1 || s.goal(child.GoalID).GoalRevision != 1 {
		t.Fatal("held revision leaked", child, err)
	}
	text := "found it"
	finding, err := s.Publish("one", Input{Finding: &text})
	if err != nil || finding.GoalRevision != 2 || finding.GoalID != id {
		t.Fatal(finding, err)
	}
	r, err := s.Publish("one", Input{Reserve: &g0.Scope})
	if err != nil || r.GoalID != "" || r.GoalRevision != 0 {
		t.Fatal("reservation linked", r, err)
	}
	drop, err := s.Publish("one", Input{Drop: &id})
	if err != nil || drop.GoalRevision != 2 {
		t.Fatal(drop, err)
	}
	if c, _ := s.liveClaim("one"); c.GoalID != "" || c.GoalRevision != 0 {
		t.Fatal("claim kept goal", c)
	}
	r3, err := s.ReviseGoal(id, 2, "Third intent")
	if err != nil || r3.GoalRevision != 3 || len(s.goal(id).Prior) != 2 || s.goal(id).Prior[1] != r2 {
		t.Fatal(r3, err)
	}
	if e := s.goal(id).Evidence; len(e) != 1 || e[0] != finding {
		t.Fatal("evidence relabelled", e)
	}
	s.OperatorGoal("park", id, Proposal{})
	_, err = s.ReviseGoal(id, 3, "Parked")
	wantErr(t, err, "goal_not_open")
}

func TestReviseGoalBounded(t *testing.T) {
	s := &State{}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "v1"})
	for rev := 1; rev <= maxPrior; rev++ {
		if _, err := s.ReviseGoal(g.GoalID, rev, fmt.Sprint("v", rev+1)); err != nil {
			t.Fatal(rev, err)
		}
	}
	seq := s.Sequence
	_, err := s.ReviseGoal(g.GoalID, maxPrior+1, "overflow")
	wantErr(t, err, "revisions_full")
	if cur := s.goal(g.GoalID); len(cur.Prior) != maxPrior || cur.Prior[0] != g || cur.Text != fmt.Sprint("v", maxPrior+1) || s.Sequence != seq {
		t.Fatal("history evicted or changed", cur)
	}
	if _, err := Read(saveBoard(t, s)); err != nil {
		t.Fatal("full history unreadable", err)
	}
}

func TestRevisionNeeds(t *testing.T) {
	s := &State{Claims: []Mark{
		{Kind: "claim", Scope: ".", Actor: "wide", ProcessID: "one", InstanceID: "r"},
		{Kind: "claim", Scope: "api", Actor: "narrow", ProcessID: "two"},
		{Kind: "claim", Scope: "api", Actor: "helper", ProcessID: "three"},
	}}
	goal, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Fix retries"})
	id := goal.GoalID
	parallel, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Parallel"})
	elsewhere, _ := s.OperatorGoal("goal", "api/x", Proposal{Text: "Elsewhere"})
	if _, err := s.ReviseGoal(id, 1, "Fix retries for real"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish("three", Input{Take: &elsewhere.GoalID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish("one", Input{Take: &id}); err != nil {
		t.Fatal(err)
	}
	q := "Should retries keep the ID?"
	n2, err := s.Publish("one", Input{Need: &q})
	if err != nil || n2.Scope != "api" || n2.GoalID != id || n2.GoalRevision != 2 {
		t.Fatal("scope not narrowed to goal", n2, err)
	}
	seq := s.Sequence
	if again, err := s.Publish("one", Input{Need: &q}); err != nil || again != n2 || s.Sequence != seq {
		t.Fatal("retry not preserved", again, err)
	}
	invite, err := s.Publish("one", Input{Invite: &Invitation{Actor: "narrow", Text: q}})
	if err != nil || invite.To != "narrow" || invite.GoalRevision != 2 || invite.NeedID == n2.NeedID {
		t.Fatal(invite, err)
	}
	plain, err := s.Publish("two", Input{Need: &q})
	if err != nil || plain.GoalID != "" || plain.GoalRevision != 0 || plain.NeedID == n2.NeedID {
		t.Fatal("unclaimed goal linked", plain, err)
	}
	op, err := s.Operator("api", Input{Need: &q})
	if err != nil || op.GoalID != "" || op.GoalRevision != 0 {
		t.Fatal(op, err)
	}
	reply, err := s.Publish("three", Input{Answer: &Answer{ID: n2.NeedID, Text: "Yes"}})
	if err != nil || reply.Actor != "helper" || reply.GoalID != id || reply.GoalRevision != 2 || reply.Scope != "api" {
		t.Fatal("cross-goal answer relabelled", reply, err)
	}
	opReply, err := s.Operator("", Input{Answer: &Answer{ID: n2.NeedID, Text: "Agreed"}})
	if err != nil || opReply.GoalID != id || opReply.GoalRevision != 2 {
		t.Fatal(opReply, err)
	}

	s.Publish("one", Input{Drop: &id})
	if _, err := s.ReviseGoal(id, 2, "Third intent"); err != nil {
		t.Fatal(err)
	}
	if n := s.Needs[0]; n != n2 {
		t.Fatal("open need relabelled", n)
	}
	s.Publish("one", Input{Take: &id})
	n3, err := s.Publish("one", Input{Need: &q})
	if err != nil || n3.NeedID == n2.NeedID || n3.GoalRevision != 3 {
		t.Fatal("revisions collapsed", n3, err)
	}
	s.Publish("one", Input{Drop: &id})
	s.Publish("one", Input{Take: &parallel.GoalID})
	np, err := s.Publish("one", Input{Need: &q})
	if err != nil || np.NeedID == n2.NeedID || np.NeedID == n3.NeedID || np.GoalID != parallel.GoalID || np.GoalRevision != 1 {
		t.Fatal("goals collapsed", np, err)
	}
	late, err := s.Publish("three", Input{Answer: &Answer{ID: n2.NeedID, Text: "Late"}})
	if err != nil || late.GoalRevision != 2 || late.Scope != "api" {
		t.Fatal("late reply rescoped", late, err)
	}
	resolved, err := s.Publish("one", Input{Resolve: &n2.NeedID})
	if err != nil || resolved.GoalID != id || resolved.GoalRevision != 2 {
		t.Fatal("resolution relabelled", resolved, err)
	}
	if note := s.Notes[len(s.Notes)-1]; note != resolved {
		t.Fatal(note)
	}

	if _, err := s.OperatorGoal("done", id, Proposal{}); err != nil {
		t.Fatal(err)
	}
	_, err = s.OperatorGoal("forget", id, Proposal{})
	wantErr(t, err, "goal_in_use")
	for _, n := range []Mark{n3, invite} {
		if _, err := s.Operator("", Input{Resolve: &n.NeedID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.OperatorGoal("forget", id, Proposal{}); err != nil {
		t.Fatal(err)
	}
}

func TestNeedUnderNarrowGoalRequiresCoverage(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: "api", Actor: "narrow", ProcessID: "two", GoalID: "forged", GoalRevision: 7}}}
	q := "question"
	n, err := s.Publish("two", Input{Need: &q})
	if err != nil || n.GoalID != "" || n.GoalRevision != 0 {
		t.Fatal("unknown goal linked", n, err)
	}
	g, _ := s.OperatorGoal("goal", "web", Proposal{Text: "Elsewhere"})
	s.Claims[0].GoalID, s.Claims[0].GoalRevision = g.GoalID, 1
	_, err = s.Publish("two", Input{Need: &q})
	wantErr(t, err, "invalid_scope")
	if err := s.Start(Mark{ProcessID: "p", Actor: "peer", Scope: "api", GoalID: g.GoalID, GoalRevision: 1}); err != nil || s.Claims[1].GoalID != "" || s.Claims[1].GoalRevision != 0 {
		t.Fatal("start linked a goal", s.Claims[1], err)
	}
}

func TestRevisionPersistence(t *testing.T) {
	at := time.Now().UTC()
	legacy := &State{
		Goals: []Goal{{
			Mark:     Mark{Kind: "goal", GoalID: "g1", Scope: "api", Actor: "a", Text: "t", At: at},
			State:    "open",
			Evidence: []Mark{{Kind: "finding", GoalID: "g1", Scope: "api", Actor: "a", ProcessID: "p", Text: "f", At: at}},
		}},
		Claims: []Mark{{Kind: "claim", GoalID: "g1", Scope: ".", Actor: "a", ProcessID: "p", At: at}},
		Needs:  []Mark{{Kind: "need", NeedID: "n1", Scope: "api", Actor: "a", Text: "q", At: at}},
	}
	s, err := Read(saveBoard(t, legacy))
	if err != nil {
		t.Fatal(err)
	}
	if g := s.goal("g1"); g.GoalRevision != 1 || g.Evidence[0].GoalRevision != 1 || s.Claims[0].GoalRevision != 1 {
		t.Fatal("legacy revision not read as 1", g, s.Claims)
	}
	if s.Needs[0].GoalID != "" || s.Needs[0].GoalRevision != 0 {
		t.Fatal("unlinked need attached", s.Needs[0])
	}
	s.Claims = nil
	if _, err := s.ReviseGoal("g1", 1, "t2"); err != nil {
		t.Fatal(err)
	}
	s, err = Read(saveBoard(t, s))
	if err != nil {
		t.Fatal(err)
	}
	want := legacy.Goals[0].Mark
	want.GoalRevision = 1
	if g := s.goal("g1"); g.GoalRevision != 2 || len(g.Prior) != 1 || g.Prior[0] != want || g.Evidence[0].GoalRevision != 1 {
		t.Fatal("history not persisted", g)
	}

	for name, corrupt := range map[string]func(*State){
		"revision without prior": func(s *State) { s.Goals[0].GoalRevision = 3 },
		"prior revision gap":     func(s *State) { s.Goals[0].Prior[0].GoalRevision = 2 },
		"prior unversioned":      func(s *State) { s.Goals[0].Prior[0].GoalRevision = 0 },
		"prior other goal":       func(s *State) { s.Goals[0].Prior[0].GoalID = "g2" },
		"prior other scope":      func(s *State) { s.Goals[0].Prior[0].Scope = "web" },
		"prior other parent":     func(s *State) { s.Goals[0].Prior[0].Parent = "g2" },
		"prior bad text":         func(s *State) { s.Goals[0].Prior[0].Text = "" },
		"prior no author":        func(s *State) { s.Goals[0].Prior[0].Actor = "" },
		"future evidence":        func(s *State) { s.Goals[0].Evidence[0].GoalRevision = 3 },
		"negative need":          func(s *State) { s.Needs[0].GoalID, s.Needs[0].GoalRevision = "g1", -1 },
		"unlinked revision":      func(s *State) { s.Needs[0].GoalRevision = 1 },
		"history too long": func(s *State) {
			g := &s.Goals[0]
			for len(g.Prior) <= maxPrior {
				p := g.Prior[0]
				p.GoalRevision = len(g.Prior) + 1
				g.Prior = append(g.Prior, p)
			}
			g.GoalRevision = len(g.Prior) + 1
		},
	} {
		c := *s
		c.Goals = []Goal{s.Goals[0]}
		c.Goals[0].Prior = append([]Mark(nil), s.Goals[0].Prior...)
		c.Goals[0].Evidence = append([]Mark(nil), s.Goals[0].Evidence...)
		c.Needs = append([]Mark(nil), s.Needs...)
		corrupt(&c)
		if _, err := Read(saveBoard(t, &c)); err == nil {
			t.Fatal("accepted", name)
		}
	}
	if _, err := Read(saveBoard(t, s)); err != nil {
		t.Fatal("corruption leaked into source", err)
	}
}

func TestRevisionFocusIsolation(t *testing.T) {
	s := &State{}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "v1"})
	s.ReviseGoal(g.GoalID, 1, "v2")
	scope := "api"
	w := Watch{}
	v, err := s.Inspect("", &w, Input{Focus: &scope})
	if err != nil || len(v.Goals) != 1 || len(v.Goals[0].Prior) != 1 {
		t.Fatal(v, err)
	}
	v.Goals[0].Prior[0].Text = "mutated"
	if s.Goals[0].Prior[0].Text != "v1" {
		t.Fatal("view aliases history")
	}
	again, _ := v.Focus(".")
	again.Goals[0].Prior[0].Text = "again"
	if v.Goals[0].Prior[0].Text != "mutated" {
		t.Fatal("focus aliases history")
	}
	held := v.Goals[0].Prior
	if _, err := s.ReviseGoal(g.GoalID, 2, "v3"); err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Text != "mutated" || s.Goals[0].Prior[1].Text != "v2" {
		t.Fatal("revision wrote through a snapshot")
	}
}
