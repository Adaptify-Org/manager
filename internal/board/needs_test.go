package board

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Verifies: S1.7.4.
func TestNeedLifecycle(t *testing.T) {
	s := State{Claims: []Mark{{Kind: "claim", Scope: "api", ProcessID: "one", Actor: "editor", InstanceID: "main"}, {Kind: "claim", Scope: "api2", ProcessID: "other", Actor: "review"}}}
	q := "Should retries keep the ID?"
	need, err := s.Publish("one", Input{Need: &q})
	if err != nil || need.NeedID == "" {
		t.Fatal(need, err)
	}
	s.Reconcile(func(p string) (string, time.Time) {
		if p == "one" {
			return "succeeded", time.Now()
		}
		return "running", time.Time{}
	})
	for i := range maxChanges + 3 {
		text := fmt.Sprint(i)
		s.Publish("other", Input{Finding: &text})
	}
	w := Watch{Scope: "api", Cursor: s.Sequence}
	if _, err := s.Publish("one", Input{Resolve: &need.NeedID}); err == nil {
		t.Fatal("expired sender")
	}
	if _, err := s.Publish("other", Input{Resolve: &need.NeedID}); err == nil {
		t.Fatal("peer closed request")
	}
	reply := Input{Answer: &Answer{ID: need.NeedID, Text: "See test 3"}}
	for range 2 {
		a, err := s.Publish("other", reply)
		if err != nil || a.Actor != "review" || a.Scope != "api" {
			t.Fatal(a, err)
		}
	}
	if _, err := s.Operator("", Input{Answer: &Answer{ID: need.NeedID, Text: "Keep the original ID"}}); err != nil {
		t.Fatal(err)
	}
	var events []string
	s.Replay("editor", &w, func(m Mark) bool { events = append(events, m.Notification()); return true })
	if len(events) != 2 || !strings.Contains(events[1], "@user #"+need.NeedID) {
		t.Fatal(events)
	}
	for scope, count := range map[string]int{"api": 3, "api2": 0, ".": 3} {
		v, err := s.Inspect("", &w, Input{Focus: &scope})
		if err != nil || len(v.Needs) != count {
			t.Fatal(v, err)
		}
		if count > 0 {
			v.Needs[0].Text = "mutated"
		}
	}
	s.Claims = append(s.Claims, Mark{Kind: "claim", Scope: "api", Actor: "editor", ProcessID: "next", InstanceID: "main"})
	if _, err := s.Publish("next", Input{Resolve: &need.NeedID}); err != nil {
		t.Fatal(err)
	}
	if len(s.Needs) != 0 || len(s.Notes) != maxNotes || s.Notes[maxNotes-4].Text != q || s.Notes[maxNotes-1].Kind != "resolved" || s.Sequence != w.Cursor+1 {
		t.Fatal("lost thread or replayed replies")
	}
	if _, err := s.Publish("other", reply); err == nil {
		t.Fatal("answered resolved need")
	}
}

// Verifies: S1.7.4.
func TestNeedBounds(t *testing.T) {
	s := State{Claims: []Mark{{Kind: "claim", Scope: "api", ProcessID: "agent", Actor: "editor"}}}
	q := "What changed?"
	for _, text := range []string{"", " ", "a\nb", strings.Repeat("a", 513)} {
		if _, err := s.Operator("api", Input{Need: &text}); err == nil {
			t.Fatal(text)
		}
	}
	for _, in := range []Input{{Need: &q, Finding: &q}, {Need: &q, Watch: &q}, {Need: &q, Focus: &q}, {Need: &q, Reserve: &q}, {Need: &q, Resolve: &q}, {Resolve: &q, Answer: &Answer{ID: q, Text: q}}} {
		if _, err := s.Publish("agent", in); err == nil {
			t.Fatal(in)
		}
	}
	if s.Sequence != 0 {
		t.Fatal(s)
	}
	var last Mark
	for i := range maxNeeds {
		text := fmt.Sprint(i)
		m, err := s.Operator("api", Input{Need: &text})
		if err != nil {
			t.Fatal(err)
		}
		last = m
		if again, err := s.Operator("api", Input{Need: &text}); err != nil || again != m {
			t.Fatal(again, err)
		}
	}
	if _, err := s.Operator("api", Input{Need: &q}); err == nil || s.Sequence != maxNeeds {
		t.Fatal(s.Sequence, err)
	}
	for i := range maxAnswers {
		_, err := s.Publish("agent", Input{Answer: &Answer{ID: last.NeedID, Text: fmt.Sprint(i)}})
		if (err == nil) != (i < maxAnswers-1) {
			t.Fatal(i, err)
		}
	}
	if _, err := s.Operator("", Input{Answer: &Answer{ID: last.NeedID, Text: q}}); err != nil {
		t.Fatal("no room for operator", err)
	}
	if _, err := s.Operator("", Input{Answer: &Answer{ID: last.NeedID, Text: "too many"}}); err == nil {
		t.Fatal("thread limit ignored")
	}
	if _, err := s.Operator("", Input{Resolve: &last.NeedID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Operator("api", Input{Need: &q}); err != nil {
		t.Fatal(err)
	}
}
