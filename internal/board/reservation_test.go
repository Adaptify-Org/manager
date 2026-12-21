package board

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

// Verifies: S1.7.3.
func TestReservationLifecycle(t *testing.T) {
	a := Mark{Kind: "claim", Scope: "src", Actor: "A", ProcessID: "p1", InstanceID: "r1"}
	b := Mark{Kind: "claim", Scope: ".", Actor: "B", ProcessID: "p2", InstanceID: "r2"}
	s := State{Claims: []Mark{a, b}}
	parent, child := "src", "src/api"

	check := func(owner Mark, scope string, release bool) Mark {
		t.Helper()
		in := Input{Reserve: &scope}
		kind := "reserved"
		if release {
			in, kind = Input{Release: &scope}, "unreserved"
		}
		seq := s.Sequence
		before := time.Now()
		got, err := s.Publish(owner.ProcessID, in)
		if err != nil {
			t.Fatal(err)
		}
		want := owner
		want.Kind, want.Scope, want.At = kind, scope, got.At
		if got != want || got.At.Location() != time.UTC || got.At.Before(before) || got.At.After(time.Now()) {
			t.Fatalf("unexpected %s mark: %+v", kind, got)
		}
		if s.Sequence != seq+1 || len(s.Changes) != int(seq+1) || s.Changes[seq] != got || len(s.Notes) != 0 {
			t.Fatalf("incorrect recording: %+v", s)
		}
		return got
	}

	first := check(a, parent, false)
	before := reservationSnapshot(s)
	got, err := s.Publish("p1", Input{Reserve: &parent})
	if err != nil || got != first || !reflect.DeepEqual(s, before) {
		t.Fatalf("retry changed reservation: %+v, %v, state %+v", got, err, s)
	}
	second := check(b, child, false)
	if len(s.Reservations) != 2 || !slices.Contains(s.Reservations, first) || !slices.Contains(s.Reservations, second) {
		t.Fatalf("expected both exact labels: %+v", s.Reservations)
	}
	check(a, parent, true)
	if !slices.Equal(s.Reservations, []Mark{second}) {
		t.Fatalf("release affected peer: %+v", s.Reservations)
	}
	check(b, child, true)
	if len(s.Reservations) != 0 || !slices.Equal(s.Claims, []Mark{a, b}) {
		t.Fatalf("unexpected final state: %+v", s)
	}
	check(a, child, false)
	check(b, ".", false)
}

func reservationSnapshot(s State) State {
	s.Claims = slices.Clone(s.Claims)
	s.Reservations = slices.Clone(s.Reservations)
	s.Changes = slices.Clone(s.Changes)
	s.Notes = slices.Clone(s.Notes)
	return s
}

// Verifies: S1.7.3.
func TestReservationRejections(t *testing.T) {
	s := State{Claims: []Mark{
		{Kind: "claim", Scope: "src", Actor: "A", ProcessID: "p1"},
		{Kind: "claim", Scope: ".", Actor: "A", ProcessID: "p2"},
		{Scope: ".", Actor: "B", ProcessID: "pending"},
	}}
	label, other, outside, bad, empty := "src/api", "src/ui", "src2", "src/../api", ""
	if _, err := s.Publish("p1", Input{Reserve: &label}); err != nil {
		t.Fatal(err)
	}
	reject := func(process string, in Input, want string) {
		t.Helper()
		before := reservationSnapshot(s)
		_, err := s.Publish(process, in)
		if err == nil || err.Error() != want || !reflect.DeepEqual(s, before) {
			t.Fatalf("expected %s without mutation, got %v, state %+v", want, err, s)
		}
	}
	reject("p1", Input{Reserve: &label, Release: &label}, "invalid_mark")
	reject("p1", Input{Reserve: &label, Finding: &other}, "invalid_mark")
	reject("p1", Input{Release: &label, Trail: &other}, "invalid_mark")
	reject("p1", Input{Release: &label, Watch: &empty}, "invalid_mark")
	reject("p2", Input{Reserve: &bad}, "invalid_scope")
	reject("p2", Input{Release: &empty}, "invalid_scope")
	reject("p1", Input{Reserve: &outside}, "invalid_scope")
	reject("p1", Input{Release: &outside}, "invalid_scope")
	reject("pending", Input{Reserve: &other}, "claim_required")
	reject("missing", Input{Release: &label}, "claim_required")
	reject("p2", Input{Reserve: &label}, "scope_busy")
	reject("p1", Input{Reserve: &other}, "reservation_limit")
	reject("p2", Input{Release: &label}, "not_reserved")
	reject("p1", Input{Release: &other}, "not_reserved")
}

// Verifies: S1.7.3.
func TestReservationLostProcess(t *testing.T) {
	s := State{Claims: []Mark{{Kind: "claim", Scope: ".", Actor: "a", ProcessID: "p"}}}
	scope := "runtime"
	if _, err := s.Publish("p", Input{Reserve: &scope}); err != nil {
		t.Fatal(err)
	}
	s.Reconcile(func(string) (string, time.Time) { return "", time.Time{} })
	if len(s.Claims) != 0 || len(s.Reservations) != 0 || len(s.Changes) != 2 || s.Changes[1].Kind != "unreserved" {
		t.Fatal("orphaned reservation", s)
	}
}
