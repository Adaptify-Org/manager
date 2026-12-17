package board

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// Verifies: S1.7.3.
func TestViewFocusSnapshot(t *testing.T) {
	marks := func(kind string) []Mark {
		return []Mark{
			{Kind: kind, Scope: "board/focus/z", Actor: "first"},
			{Kind: kind, Scope: "board/focused"},
			{Kind: kind, Scope: "board"},
			{Kind: kind, Scope: "board/focus", Actor: "second"},
			{Kind: kind, Scope: "other/focus"},
			{Kind: kind, Scope: "board/focus/a/b", Actor: "third"},
		}
	}
	fixture := func() View {
		return View{
			Claims:       marks("claim"),
			Reservations: marks("reserved"),
			Notes:        marks("finding"),
			Watching:     "other",
			OwnScope:     "board",
		}
	}
	selected := func(ms []Mark) []Mark {
		return []Mark{ms[0], ms[3], ms[5]}
	}
	for _, scope := range []string{"board/focus", "."} {
		t.Run(scope, func(t *testing.T) {
			src, want := fixture(), fixture()
			if scope != "." {
				want.Claims = selected(want.Claims)
				want.Reservations = selected(want.Reservations)
				want.Notes = selected(want.Notes)
			}
			got, err := src.Focus(scope)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v, want %#v", got, want)
			}
			got.Claims[0].Actor = "changed"
			got.Reservations[0].Actor = "changed"
			got.Notes[0].Actor = "changed"
			if !reflect.DeepEqual(src, fixture()) {
				t.Fatal("Focus mutated the source or shared its slice storage")
			}
		})
	}
}

// Verifies: S1.7.3.
func TestViewFocusInvalidScope(t *testing.T) {
	src := View{Claims: []Mark{{Scope: "board"}}, Watching: ".", OwnScope: "board"}
	for _, scope := range []string{"", "../board", "board//focus"} {
		got, err := src.Focus(scope)
		if err == nil || err.Error() != "invalid_scope" || !reflect.DeepEqual(got, View{}) {
			t.Errorf("Focus(%q) = %#v, %v, want zero View and invalid_scope", scope, got, err)
		}
	}
}

// Verifies: S1.7.3.
func TestViewFocusEmptyArrays(t *testing.T) {
	for _, src := range []View{{}, {
		Claims:       []Mark{{Scope: "other"}},
		Reservations: []Mark{{Scope: "other"}},
		Notes:        []Mark{{Scope: "other"}},
	}} {
		got, err := src.Focus("board")
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != `{"claims":[],"notes":[]}` {
			t.Errorf("unexpected empty snapshot JSON %s", data)
		}
	}
}

// Read one of eight work areas on a board with a full note history.
// Verifies: S1.7.3.
func TestFocusedBoardResponse(t *testing.T) {
	var s State
	for _, area := range []string{"api", "api2", "web", "cli", "db", "docs", "tests", "build"} {
		claim := Mark{Kind: "claim", Scope: area, Actor: area, ProcessID: area + "-run"}
		s.Claims = append(s.Claims, claim)
		label := area + "/review"
		if _, err := s.Publish(claim.ProcessID, Input{Reserve: &label}); err != nil {
			t.Fatal(err)
		}
		for range 4 {
			msg := "Review the changes for " + area
			if _, err := s.Publish(claim.ProcessID, Input{Finding: &msg}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Use stable timestamps for the serialized-size comparison.
	for _, marks := range [][]Mark{s.Notes, s.Claims, s.Reservations} {
		for i := range marks {
			marks[i].At = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	watch := Watch{Scope: "docs", Cursor: 2}
	scope := "api"
	full, err := s.Inspect("api-run", &watch, Input{})
	if err != nil {
		t.Fatal(err)
	}
	focused, err := s.Inspect("api-run", &watch, Input{Focus: &scope})
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Notes) != 32 || len(focused.Claims) != 1 || len(focused.Reservations) != 1 || len(focused.Notes) != 4 || focused.Reservations[0].Scope != "api/review" {
		t.Fatal("unexpected focused response", focused)
	}
	if watch != (Watch{Scope: "docs", Cursor: 2}) || focused.Watching != "docs" || focused.OwnScope != "api" {
		t.Fatal(watch, focused)
	}
	all, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	part, err := json.Marshal(focused)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("board JSON: %d bytes full, %d focused", len(all), len(part))
}
