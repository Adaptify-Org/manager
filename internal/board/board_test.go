package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A full inbox pauses a watch. A later refresh signals a missed window.
// Scopes match complete segments and a writer never notifies itself.
// Verifies: S1.7.3.
func TestBoardReplay(t *testing.T) {
	s := State{}
	w := Watch{Scope: "runtime"}
	for _, m := range []Mark{
		{Kind: "finding", Scope: "runtime2", Actor: "peer"},
		{Kind: "trail", Scope: "runtime", Actor: "me"},
		{Kind: "finding", Scope: "runtime/a", Actor: "peer"},
		{Kind: "released", Scope: "runtime", Actor: "peer"},
	} {
		s.record(m)
	}
	s.Replay("me", &w, func(m Mark) bool { return false })
	if w.Cursor != 2 {
		t.Fatal("skipped pending change", w)
	}
	if _, err := s.Inspect("", &w, Input{Watch: &w.Scope}); err != nil || w.Cursor != 2 {
		t.Fatal("reset replay", w, err)
	}
	var got []string
	send := func(m Mark) bool { got = append(got, m.Kind); return true }
	s.Replay("me", &w, send)
	s.Replay("me", &w, send)
	if strings.Join(got, ",") != "finding,released" || w.Cursor != 4 {
		t.Fatal(got, w)
	}
	for i := range maxChanges + 3 {
		s.record(Mark{Kind: "finding", Actor: "peer", Scope: "runtime", Text: fmt.Sprint(i)})
	}
	got = nil
	s.Replay("me", &w, send)
	if len(got) != maxChanges+1 || got[0] != "refresh" || len(s.Notes) != maxNotes || s.Notes[maxNotes-1].Text != fmt.Sprint(maxChanges+2) {
		t.Fatal(got, len(s.Notes))
	}
}

// An uncommitted reservation stays invisible. Reading the board or knowing
// another Process ID gives no claim to a caller that has none.
// Verifies: S1.7.3.
func TestBoardClaim(t *testing.T) {
	var s State
	if err := s.Start(Mark{ProcessID: "p", Actor: "peer", Scope: "runtime/a"}); err != nil {
		t.Fatal(err)
	}
	s.Reconcile(func(string) (string, time.Time) { return "", time.Time{} })
	if len(s.Claims) != 0 || s.Sequence != 0 {
		t.Fatal("ghost event")
	}
	if err := s.Start(Mark{ProcessID: "p", Actor: "peer", Scope: "runtime/a"}); err != nil {
		t.Fatal(err)
	}
	s.Reconcile(func(string) (string, time.Time) { return "running", time.Time{} })
	text := "answer"
	if _, err := s.Publish("other", Input{Finding: &text}); err == nil {
		t.Fatal("published without claim")
	}
	for _, bad := range []string{"", " ", "one\ntwo", "\x1b[31m", strings.Repeat("x", 513)} {
		if _, err := s.Publish("p", Input{Finding: &bad}); err == nil {
			t.Fatal("published unsafe text")
		}
	}
	if _, err := s.Publish("p", Input{Finding: &text}); err != nil {
		t.Fatal(err)
	}
	s.Reconcile(func(string) (string, time.Time) { return "stopped", time.Now() })
	if len(s.Claims) != 0 || len(s.Notes) != 2 || s.Notes[1].Text != "stopped" {
		t.Fatal(s.Notes)
	}
}

// A board an earlier build wrote names a claim's instance runner_id. It
// reads as instance_id and is written back so; any other unknown field
// still makes the board unavailable.
// Verifies: S1.7.3.
func TestEarlierBoard(t *testing.T) {
	id := strings.Repeat("a", 64)
	claim := `{"kind":"claim","scope":".","actor":"chat","process_id":"P","runner_id":"` + id + `","at":"2026-12-15T09:00:00Z"}`
	path := filepath.Join(t.TempDir(), "board.json")
	for _, tc := range []struct{ name, claim string }{{"earlier", claim}, {"unknown", strings.Replace(claim, "runner_id", "other_id", 1)}} {
		if err := os.WriteFile(path, []byte(`{"claims":[`+tc.claim+`],"notes":[],"changes":[],"sequence":0}`), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := Read(path)
		if tc.name == "unknown" {
			if err == nil {
				t.Fatal("read an unknown field")
			}
			continue
		}
		if err != nil || len(s.Claims) != 1 || s.Claims[0].InstanceID != id {
			t.Fatal("lost the instance", s, err)
		}
		if data, err := json.Marshal(s.Claims[0]); err != nil || !strings.Contains(string(data), `"instance_id":"`+id+`"`) || strings.Contains(string(data), "runner") {
			t.Fatal("written back with the earlier name", string(data), err)
		}
	}
}
