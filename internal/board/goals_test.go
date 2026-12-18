package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGoalContinuity(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "wide", ProcessID: "one"}, {Kind: "claim", Scope: "api", Actor: "narrow", ProcessID: "two"}, {Kind: "claim", Scope: "api2", Actor: "other", ProcessID: "three"}}}
	w := Watch{Scope: "api/retry"}
	p := Proposal{Text: "Investigate lost work"}
	goal, err := s.OperatorGoal("goal", "api/retry", p)
	if err != nil || goal.Actor != "@user" {
		t.Fatal(goal, err)
	}
	id := goal.GoalID
	if retry, err := s.OperatorGoal("goal", goal.Scope, p); err != nil || retry != goal || s.Sequence != 1 {
		t.Fatal(retry, err)
	}
	if _, err := s.Publish("one", Input{Take: &id}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish("one", Input{Take: &id}); err != nil || s.Sequence != 2 {
		t.Fatal("take retry", err)
	}
	if _, err := s.OperatorGoal("done", id, Proposal{}); err == nil {
		t.Fatal("closed while busy")
	}
	for _, who := range []string{"two", "three", "missing"} {
		if _, err := s.Publish(who, Input{Take: &id}); err == nil {
			t.Fatal(who)
		}
	}
	text := "See test: recovery after retry"
	mark, err := s.Publish("one", Input{Finding: &text})
	if err != nil || mark.Scope != goal.Scope || mark.GoalID != id {
		t.Fatal(mark, err)
	}
	v, err := s.Inspect("two", &w, Input{Focus: &goal.Scope})
	if err != nil || len(v.Goals) != 1 || len(v.Claims) != 0 || v.Goals[0].Holder.Actor != "wide" {
		t.Fatal(v, err)
	}
	v.Goals[0].Holder.Actor = "forged"
	v.Goals[0].Evidence[0].Text = "changed"
	if s.Claims[0].Actor != "wide" || s.Goals[0].Evidence[0].Text != text {
		t.Fatal("snapshot aliases source")
	}
	s.Reconcile(func(who string) (string, time.Time) {
		if who == "one" {
			return "failed", time.Now()
		}
		return "running", time.Time{}
	})
	var kinds []string
	s.Replay("observer", &w, func(m Mark) bool { kinds = append(kinds, m.Kind); return strings.Contains(m.Notification(), id) })
	if strings.Join(kinds, ",") != "goal,take,finding,drop,trail" {
		t.Fatal(kinds)
	}
	for range maxChanges + 2 {
		s.Publish("three", Input{Finding: &text})
	}
	path := filepath.Join(t.TempDir(), "board.json")
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err = Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if g := s.goal(id); g.State != "open" || len(g.Evidence) != 2 || g.Evidence[0] != mark || g.Evidence[1].Text != "failed" {
		t.Fatal(g)
	}
	if _, err = s.Publish("two", Input{Take: &id}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Publish("three", Input{Drop: &id}); err == nil {
		t.Fatal("dropped peer")
	}
	if _, err = s.Publish("two", Input{Drop: &id}); err != nil {
		t.Fatal(err)
	}
	s.OperatorGoal("park", id, Proposal{})
	if _, err = s.Publish("two", Input{Take: &id}); err == nil {
		t.Fatal("parked goal taken")
	}
	if _, err = s.OperatorGoal("reopen", id, Proposal{}); err != nil {
		t.Fatal(err)
	}
	child, err := s.Publish("two", Input{Goal: &Proposal{Text: "Check indexes", Parent: id}})
	if err != nil || child.Actor != "narrow" || child.Parent != id {
		t.Fatal(child, err)
	}
	s.OperatorGoal("done", id, Proposal{})
	if _, err = s.OperatorGoal("forget", id, Proposal{}); err == nil {
		t.Fatal("orphaned child")
	}
	for _, key := range []string{child.GoalID, id} {
		for _, action := range []string{"done", "forget"} {
			if _, err = s.OperatorGoal(action, key, Proposal{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(s.Goals) != 0 {
		t.Fatal(s.Goals)
	}
}

func TestGoalBoundaries(t *testing.T) {
	s := State{Claims: []Mark{{Kind: "claim", Actor: "tester", ProcessID: "a", Scope: "api"}}}
	id := "unknown"
	for _, in := range []Input{{Goal: &Proposal{Text: "one\ntwo"}}, {Goal: &Proposal{Text: "valid", Parent: id}}, {Goal: &Proposal{Text: "text"}, Finding: &id}, {Take: &id, Watch: &id}, {Drop: &id, Need: &id}} {
		if in.IsView() {
			t.Fatal(in)
		}
		if _, err := s.Publish("a", in); err == nil || s.Sequence != 0 {
			t.Fatal(in)
		}
	}
	g, _ := s.OperatorGoal("goal", "api2", Proposal{Text: "different"})
	if _, err := s.Publish("a", Input{Take: &g.GoalID}); err == nil {
		t.Fatal("outside scope")
	}
	for i := 1; i < maxGoals; i++ {
		if _, err := s.OperatorGoal("goal", "api", Proposal{Text: strings.Repeat("a", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.OperatorGoal("goal", ".", Proposal{Text: "overflow"}); err == nil {
		t.Fatal("unbounded")
	}
}
