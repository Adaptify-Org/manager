package board

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func kinds(ms []Mark) string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Kind)
	}
	return strings.Join(out, ",")
}

func exits(states map[string]string) func(string) (string, time.Time) {
	return func(p string) (string, time.Time) {
		if st, ok := states[p]; ok {
			return st, time.Now().UTC()
		}
		return "running", time.Time{}
	}
}

func TestSubmitWorkReplay(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "lead", ProcessID: "p"}}}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Ship retries"})
	id := g.GoalID
	sub := rand.Text()
	note, err := s.SubmitWork(id, 1, "note", "", "Prefer small PRs", sub, 7)
	if err != nil || note.Kind != "note" || note.Actor != operator || note.Submission != sub || note.Registration != 7 || note.GoalRevision != 1 || note.Scope != "api" {
		t.Fatal(note, err)
	}
	seq := s.Sequence
	if again, err := s.SubmitWork(id, 1, "note", "", "Prefer small PRs", sub, 7); err != nil || again != note || s.Sequence != seq || len(s.goal(id).Journal) != 1 {
		t.Fatal("replay not idempotent", again, err)
	}
	for _, bad := range []func() (Mark, error){
		func() (Mark, error) { return s.SubmitWork(id, 1, "note", "", "Other text", sub, 7) },
		func() (Mark, error) { return s.SubmitWork(id, 1, "note", "", "Prefer small PRs", sub, 8) },
		func() (Mark, error) { return s.SubmitWork(id, 1, "ask", "lead", "Prefer small PRs", sub, 7) },
	} {
		_, err := bad()
		wantErr(t, err, "submission_conflict")
	}
	// Identity, not text, decides: the same words with a new ID are a new request.
	twin, err := s.SubmitWork(id, 1, "note", "", "Prefer small PRs", rand.Text(), 7)
	if err != nil || twin == note || len(s.goal(id).Journal) != 2 {
		t.Fatal(twin, err)
	}
	askSub := rand.Text()
	q := "Can you check the backoff?"
	ask, err := s.SubmitWork(id, 1, "ask", "lead", q, askSub, 9)
	if err != nil || ask.Kind != "need" || ask.To != "lead" || ask.Actor != operator || ask.NeedID == "" || s.Needs[0] != ask {
		t.Fatal(ask, err)
	}
	ask2, err := s.SubmitWork(id, 1, "ask", "lead", q, rand.Text(), 9)
	if err != nil || ask2.NeedID == ask.NeedID {
		t.Fatal("asks merged by text", ask2, err)
	}
	// A model invitation with the same text is never merged with operator posts,
	// and the model's own dedup still holds.
	s.Publish("p", Input{Take: &id})
	inv, err := s.Publish("p", Input{Invite: &Invitation{Actor: "lead2", Text: q}})
	inv2, err2 := s.Publish("p", Input{Invite: &Invitation{Actor: "lead2", Text: q}})
	if err != nil || err2 != nil || inv.NeedID == ask.NeedID || inv.Submission != "" || inv2 != inv {
		t.Fatal(inv, inv2, err, err2)
	}
	if _, err := s.Operator("", Input{Resolve: &ask.NeedID}); err != nil {
		t.Fatal(err)
	}
	if again, err := s.SubmitWork(id, 1, "ask", "lead", q, askSub, 9); err != nil || again != ask || slices.ContainsFunc(s.Needs, func(n Mark) bool { return n.NeedID == ask.NeedID }) {
		t.Fatal("resolved replay reopened", again, err)
	}
	for _, c := range []struct {
		kind, to, text, sub string
		reg                 uint64
	}{
		{"note", "", "x", "short", 1}, {"note", "", "x", strings.ToLower(rand.Text()), 1}, {"note", "", "x", rand.Text(), 0},
		{"note", "lead", "x", rand.Text(), 1}, {"ask", "", "x", rand.Text(), 1}, {"ask", operator, "x", rand.Text(), 1},
		{"note", "", "a\nb", rand.Text(), 1}, {"claim", "", "x", rand.Text(), 1}, {"ask", "a\nb", "x", rand.Text(), 1},
	} {
		_, err := s.SubmitWork(id, 1, c.kind, c.to, c.text, c.sub, c.reg)
		wantErr(t, err, "invalid_mark")
	}
	_, err = s.SubmitWork("missing", 1, "note", "", "x", rand.Text(), 1)
	wantErr(t, err, "goal_not_found")
}

func TestSubmitWorkRevisionAndLateAnswer(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "helper", ProcessID: "h"}}}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "v1"})
	id := g.GoalID
	sub := rand.Text()
	ask, _ := s.SubmitWork(id, 1, "ask", "helper", "Which client?", sub, 3)
	if _, err := s.ReviseGoal(id, 1, "v2"); err != nil {
		t.Fatal(err)
	}
	_, err := s.SubmitWork(id, 1, "note", "", "late", rand.Text(), 1)
	wantErr(t, err, "stale_revision")
	if again, err := s.SubmitWork(id, 1, "ask", "helper", "Which client?", sub, 3); err != nil || again != ask {
		t.Fatal("replay after revision", again, err)
	}
	_, err = s.SubmitWork(id, 2, "ask", "helper", "Which client?", sub, 3)
	wantErr(t, err, "submission_conflict")
	late, err := s.Publish("h", Input{Answer: &Answer{ID: ask.NeedID, Text: "The new one"}})
	if err != nil || late.GoalRevision != 1 {
		t.Fatal(late, err)
	}
	res, _ := s.Operator("", Input{Resolve: &ask.NeedID})
	j := s.goal(id).Journal
	if kinds(j) != "need,answer,resolved" || j[1] != late || j[2] != res || j[2].GoalRevision != 1 {
		t.Fatal(j)
	}
	s.OperatorGoal("park", id, Proposal{})
	_, err = s.SubmitWork(id, 2, "note", "", "parked", rand.Text(), 1)
	wantErr(t, err, "goal_not_open")
}

func TestJournalReclaimAndRollover(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "worker", ProcessID: "w1"}}}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Fix"})
	id := g.GoalID
	ask, _ := s.SubmitWork(id, 1, "ask", "worker", "Status?", rand.Text(), 1)
	s.Publish("w1", Input{Take: &id})
	f := "half done"
	s.Publish("w1", Input{Finding: &f})
	s.Reconcile(exits(map[string]string{"w1": "failed"}))
	// The same Actor returns with a new Process and reclaims the goal.
	s.Claims = append(s.Claims, Mark{Kind: "claim", Scope: ".", Actor: "worker", ProcessID: "w2"})
	if _, err := s.Publish("w2", Input{Take: &id}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish("w2", Input{Answer: &Answer{ID: ask.NeedID, Text: "Resumed"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Operator("", Input{Resolve: &ask.NeedID}); err != nil {
		t.Fatal(err)
	}
	want := "need,finding,trail,answer,resolved"
	if kinds(s.goal(id).Journal) != want {
		t.Fatal(kinds(s.goal(id).Journal))
	}
	s.Claims = append(s.Claims, Mark{Kind: "claim", Scope: "web", Actor: "other", ProcessID: "o"})
	for i := range maxNotes + 2 {
		x := fmt.Sprint(i)
		s.Publish("o", Input{Finding: &x})
	}
	if slices.ContainsFunc(s.Notes, func(n Mark) bool { return n.NeedID == ask.NeedID }) {
		t.Fatal("notes did not roll over")
	}
	r, err := Read(saveBoard(t, s))
	if err != nil || kinds(r.goal(id).Journal) != want {
		t.Fatal("journal lost", err)
	}
}

func TestJournalBounds(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "w", ProcessID: "p"}}}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Fix"})
	id := g.GoalID
	ask, _ := s.SubmitWork(id, 1, "ask", "w", "Why?", rand.Text(), 1)
	s.Publish("p", Input{Take: &id})
	var err error
	for err == nil {
		_, err = s.SubmitWork(id, 1, "note", "", "n", rand.Text(), 1)
	}
	wantErr(t, err, "journal_full")
	gl := s.goal(id)
	if len(gl.Journal) != maxJournal-1 || gl.openThreads() != 1 {
		t.Fatal(len(gl.Journal))
	}
	f := "finding"
	_, err = s.Publish("p", Input{Finding: &f})
	wantErr(t, err, "journal_full")
	_, err = s.Publish("p", Input{Need: &f})
	wantErr(t, err, "journal_full")
	_, err = s.Publish("p", Input{Answer: &Answer{ID: ask.NeedID, Text: "x"}})
	wantErr(t, err, "journal_full")
	_, err = s.SubmitWork(id, 1, "ask", "w", "More?", rand.Text(), 1)
	wantErr(t, err, "journal_full")
	seq := len(gl.Journal)
	s.Reconcile(exits(map[string]string{"p": "crashed"}))
	gl = s.goal(id)
	if len(gl.Journal) != seq || gl.Unarchived != 1 || gl.Evidence[len(gl.Evidence)-1].Text != "crashed" {
		t.Fatal("exit trail lost", gl)
	}
	if _, err := s.Operator("", Input{Resolve: &ask.NeedID}); err != nil || len(s.goal(id).Journal) != maxJournal {
		t.Fatal("resolution refused", err)
	}
	r, err := Read(saveBoard(t, s))
	if err != nil || r.goal(id).Unarchived != 1 {
		t.Fatal(err)
	}
}

func TestJournalReadValidation(t *testing.T) {
	s := &State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "w", ProcessID: "p"}}}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Fix"})
	id := g.GoalID
	s.SubmitWork(id, 1, "note", "", "n", rand.Text(), 1)
	ask, _ := s.SubmitWork(id, 1, "ask", "w", "q", rand.Text(), 1)
	s.Publish("p", Input{Answer: &Answer{ID: ask.NeedID, Text: "a"}})
	if _, err := Read(saveBoard(t, s)); err != nil {
		t.Fatal(err)
	}
	for name, corrupt := range map[string]func(*State){
		"other goal":         func(s *State) { s.Goals[0].Journal[0].GoalID = "x" },
		"future revision":    func(s *State) { s.Goals[0].Journal[0].GoalRevision = 2 },
		"unversioned":        func(s *State) { s.Goals[0].Journal[0].GoalRevision = 0 },
		"other scope":        func(s *State) { s.Goals[0].Journal[0].Scope = "web" },
		"bad kind":           func(s *State) { s.Goals[0].Journal[0].Kind = "claim" },
		"bad text":           func(s *State) { s.Goals[0].Journal[0].Text = "a\nb" },
		"bad submission":     func(s *State) { s.Goals[0].Journal[0].Submission = "x" },
		"no registration":    func(s *State) { s.Goals[0].Journal[0].Registration = 0 },
		"impersonated note":  func(s *State) { s.Goals[0].Journal[0].Actor = "w" },
		"duplicate sub":      func(s *State) { s.Goals[0].Journal[1].Submission = s.Goals[0].Journal[0].Submission },
		"orphan answer":      func(s *State) { s.Goals[0].Journal[2].NeedID = "nope" },
		"open thread gone":   func(s *State) { s.Needs = nil },
		"unjournaled submit": func(s *State) { s.Needs[0].Submission = rand.Text() },
		"negative unarchive": func(s *State) { s.Goals[0].Unarchived = -1 },
		"too long": func(s *State) {
			for len(s.Goals[0].Journal) <= maxJournal {
				s.Goals[0].Journal = append(s.Goals[0].Journal, Mark{Kind: "finding", Actor: "w", Scope: "api", GoalID: id, GoalRevision: 1, Text: "f"})
			}
		},
	} {
		c := s.Copy()
		corrupt(c)
		if _, err := Read(saveBoard(t, c)); err == nil {
			t.Fatal("accepted", name)
		}
	}
	if _, err := Read(saveBoard(t, s)); err != nil {
		t.Fatal("corruption leaked into source", err)
	}
}

func TestJournalIsolationAndSize(t *testing.T) {
	s := &State{}
	g, _ := s.OperatorGoal("goal", "api", Proposal{Text: "Fix"})
	s.SubmitWork(g.GoalID, 1, "note", "", "keep", rand.Text(), 1)
	c := s.Copy()
	c.Goals[0].Journal[0].Text = "copy"
	c.SubmitWork(g.GoalID, 1, "note", "", "only copy", rand.Text(), 1)
	scope := "api"
	v, err := s.Inspect("", &Watch{}, Input{Focus: &scope})
	if err != nil {
		t.Fatal(err)
	}
	v.Goals[0].Journal[0].Text = "view"
	again, _ := v.Focus(".")
	again.Goals[0].Journal[0].Text = "again"
	held := v.Goals[0].Journal
	s.SubmitWork(g.GoalID, 1, "note", "", "later", rand.Text(), 1)
	if j := s.goal(g.GoalID).Journal; len(j) != 2 || j[0].Text != "keep" || v.Goals[0].Journal[0].Text != "view" || len(held) != 1 {
		t.Fatal("snapshots share journal storage", j)
	}
	if err := s.CheckSize(); err != nil {
		t.Fatal(err)
	}
	// Escaping amplifies '<' sixfold; the board must refuse before Read would.
	big := strings.Repeat("<", 512)
	for i := 0; s.CheckSize() == nil; i++ {
		x, err := s.OperatorGoal("goal", "api", Proposal{Text: fmt.Sprint(i)})
		if err != nil {
			t.Fatal("never reached the size cap", err)
		}
		for range maxJournal - 1 {
			s.SubmitWork(x.GoalID, 1, "note", "", big, rand.Text(), 1)
		}
	}
	if _, err := Read(saveBoard(t, s)); err != nil {
		t.Fatal("cap does not leave room under Read", err)
	}
}
