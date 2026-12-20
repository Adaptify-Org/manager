package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func standbyPost(x *pairRig, a *Harness, input string) string {
	x.t.Helper()
	pairCheck(x.t, a.SetWorking(true))
	m := x.post(a, input)
	pairCheck(x.t, a.SetWorking(false))
	return m.NeedID
}

func standbyWakes(x *pairRig, name string) (records, wakes int) {
	for _, p := range x.state().Processes {
		if p.Actor == name {
			records++
			wakes += len(p.Wakes)
		}
	}
	return
}

func TestStandbyActivation(t *testing.T) {
	x := newPairRig(t)
	h := x.host
	soon := func() time.Time { return time.Now().Add(30 * time.Minute) }
	a := x.open("steward", "1111111111111111")
	pairCheck(t, a.SetWorking(true))
	goal := x.post(a, `{"goal":{"text":"Test offline review"}}`).GoalID
	take := `{"take":"` + goal + `"}`
	x.post(a, take)
	x.post(a, `{"invite":{"actor":"edda","text":"Old invitation"}}`)
	pairCheck(t, a.SetWorking(false))

	// Validation: self, unknown peer, online Actor, long deadline, stale revision.
	for _, c := range []struct {
		name, from string
		rev        uint64
		until      time.Time
	}{
		{"edda", "edda", 1, soon()}, {"edda", "nobody", 1, soon()}, {"steward", "edda", 1, soon()},
		{"edda", "steward", 1, time.Now().Add(2 * time.Hour)}, {"edda", "steward", 2, soon()},
		{"../edda", "steward", 1, soon()},
	} {
		if s, err := h.Standby(c.name, c.rev, x.addr, goal, 1, c.from, c.until); err == nil {
			s.Close()
			t.Fatal("accepted invalid standby", c)
		}
	}
	if _, _, err := h.StandbyStatus("nobody"); err == nil {
		t.Fatal("status for unknown actor")
	}

	s, err := h.Standby("edda", 1, x.addr, goal, 1, "steward", soon())
	pairCheck(t, err)
	defer s.Close()
	if s2, err := h.Standby("edda", 1, x.addr, goal, 1, "steward", soon()); err == nil {
		s2.Close()
		t.Fatal("second waiter took the lease")
	}
	if from, until, err := h.StandbyStatus("edda"); err != nil || from != "steward" || until.Location() != time.UTC {
		t.Fatal("status", from, until, err)
	}
	sidecar := filepath.Join(h.home, standbyFile("edda"))
	if fi, err := os.Stat(sidecar); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("sidecar not private", err)
	}

	// The old need predates the standby and is ignored.
	if ok, err := s.Pending(); err != nil || ok {
		t.Fatal("old need pending", ok, err)
	}
	if _, _, err := s.Activate(t.Context(), "2222222222222222"); err == nil {
		t.Fatal("activated without work")
	}
	if n, _ := standbyWakes(x, "edda"); n != 0 {
		t.Fatal("idle activation committed a Process")
	}

	// Wrong peer.
	k := x.open("kb", "3333333333333333")
	standbyPost(x, k, `{"invite":{"actor":"edda","text":"Wrong peer"}}`)
	if ok, err := s.Pending(); err != nil || ok {
		t.Fatal("wrong peer pending", ok, err)
	}

	// Busy team: both slots in use leaves the need pending without a debit.
	pairCheck(t, k.SetWorking(true))
	pairCheck(t, a.SetWorking(true))
	x.post(a, take)
	need := x.post(a, `{"invite":{"actor":"edda","text":"Current invitation"}}`).NeedID
	if ok, err := s.Pending(); err != nil || ok {
		t.Fatal("busy team pending", ok, err)
	}
	if _, _, err := s.Activate(t.Context(), "2222222222222222"); err == nil {
		t.Fatal("busy team activated")
	}
	pairCheck(t, k.SetWorking(false))
	pairCheck(t, a.SetWorking(false))
	if ok, err := s.Pending(); err != nil || !ok {
		t.Fatal("new need not pending", ok, err)
	}
	saved, err := os.ReadFile(sidecar)
	pairCheck(t, err)
	if strings.Contains(string(saved), "Current invitation") {
		t.Fatal("sidecar holds Board text")
	}

	if _, _, err := s.Activate(t.Context(), "not-a-session"); err == nil {
		t.Fatal("accepted invalid session")
	}
	b, turn, err := s.Activate(t.Context(), "2222222222222222")
	pairCheck(t, err)
	t.Cleanup(b.Close)
	if turn.Kind != "need" || turn.From != "steward" || turn.NeedID != need || turn.Shell {
		t.Fatal("wrong turn", turn)
	}
	p := pairProc(t, x.state(), b)
	if !p.BoardOnly || p.Pairable || !p.Working || p.Listening.Remaining != 0 || len(p.Wakes) != 1 || p.SessionID != "2222222222222222" {
		t.Fatal("wrong activated process", p)
	}
	if from, _, err := h.StandbyStatus("edda"); err != nil || from != "" {
		t.Fatal("standby survived activation", from, err)
	}
	if err := h.PauseStandby("edda"); err == nil {
		t.Fatal("paused an active Actor")
	}
	if _, err := s.Pending(); err == nil {
		t.Fatal("consumed standby still pending")
	}
	out, err := b.RunBoardTurn(t.Context(), turn, func(context.Context) (string, error) { return "done", nil })
	if err != nil || out != "done" {
		t.Fatal(out, err)
	}
	if again, err := b.AdmitBoardTurn(); err != nil || again != nil {
		t.Fatal("second debit", again, err)
	}
	b.Close()

	// Restoring the sidecar never rearms the consumed grant.
	pairCheck(t, os.WriteFile(sidecar, saved, 0600))
	if _, err := s.Pending(); err == nil {
		t.Fatal("restored sidecar rearmed")
	}
	if _, _, err := s.Activate(t.Context(), "5555555555555555"); err == nil {
		t.Fatal("restored sidecar activated")
	}
	s.Close()
	s.Close()
	if _, wakes := standbyWakes(x, "edda"); wakes != 1 {
		t.Fatal("expected exactly one debit", wakes)
	}

	// A fresh waiter never replays the consumed need.
	s2, err := h.Standby("edda", 1, x.addr, goal, 1, "steward", soon())
	pairCheck(t, err)
	if ok, err := s2.Pending(); err != nil || ok {
		t.Fatal("replayed consumed need", ok, err)
	}

	// Pause revokes a pending standby while its waiter holds the lease.
	pairCheck(t, h.PauseStandby("edda"))
	if _, err := s2.Pending(); err == nil {
		t.Fatal("paused standby pending")
	}
	if err := h.PauseStandby("edda"); err == nil {
		t.Fatal("paused twice")
	}
	s2.Close()

	// Lease loss: the sidecar is ignored, and the old owner's Close never
	// removes a fresh waiter's sidecar.
	s3, err := h.Standby("edda", 1, x.addr, goal, 1, "steward", soon())
	pairCheck(t, err)
	s3.lease.Close()
	if _, err := s3.Pending(); err == nil {
		t.Fatal("pending without lease")
	}
	if from, _, err := h.StandbyStatus("edda"); err != nil || from != "" {
		t.Fatal("dead waiter reported", from, err)
	}
	s4, err := h.Standby("edda", 1, x.addr, goal, 1, "steward", soon())
	pairCheck(t, err)
	s3.Close()
	if from, _, err := h.StandbyStatus("edda"); err != nil || from != "steward" {
		t.Fatal("old owner removed fresh sidecar", from, err)
	}
	if _, err := s3.Pending(); err == nil {
		t.Fatal("closed standby pending")
	}

	// Manual open replaces the standby, even after the manual lease closes.
	pairCheck(t, a.SetWorking(true))
	x.post(a, take)
	x.post(a, `{"invite":{"actor":"edda","text":"Manual"}}`)
	pairCheck(t, a.SetWorking(false))
	if ok, err := s4.Pending(); err != nil || !ok {
		t.Fatal("new need not pending", ok, err)
	}
	manual, err := h.OpenBoardHarness(t.Context(), "edda", 1, x.addr, ".", "4444444444444444")
	pairCheck(t, err)
	if _, err := s4.Pending(); err == nil {
		t.Fatal("pending while online")
	}
	manual.Close()
	if _, err := s4.Pending(); err == nil {
		t.Fatal("pending after manual open")
	}
	if _, _, err := s4.Activate(t.Context(), "6666666666666666"); err == nil {
		t.Fatal("activated after manual open")
	}
	s4.Close()

	// Expiry.
	s5, err := h.Standby("edda", 1, x.addr, goal, 1, "steward", time.Now().Add(50*time.Millisecond))
	pairCheck(t, err)
	defer s5.Close()
	time.Sleep(80 * time.Millisecond)
	if _, err := s5.Pending(); err == nil {
		t.Fatal("expired standby pending")
	}
	if _, wakes := standbyWakes(x, "edda"); wakes != 1 {
		t.Fatal("extra debit", wakes)
	}
}
