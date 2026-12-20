package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/board"
)

// pairRig is a disposable registry for the example swarm. Harness leases
// are real; no provider, command or network is involved.
type pairRig struct {
	t    *testing.T
	host *Host
	addr InboxAddress
}

func newPairRig(t *testing.T) *pairRig {
	t.Helper()
	h, err := Open(filepath.Join(t.TempDir(), "state"), "/unused")
	pairCheck(t, err)
	team, err := agent.Load("../examples/swarm/compose.yaml")
	pairCheck(t, err)
	zero := uint64(0)
	if rev, err := h.Apply(team, &zero); err != nil || rev != 1 {
		t.Fatalf("apply: revision %d: %v", rev, err)
	}
	addr, err := BoardAddress("work", strings.Repeat("d", 64))
	pairCheck(t, err)
	return &pairRig{t: t, host: h, addr: addr}
}

func pairCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (x *pairRig) open(name, session string) *Harness {
	x.t.Helper()
	a, err := x.host.OpenBoardHarness(x.t.Context(), name, 1, x.addr, ".", session)
	pairCheck(x.t, err)
	x.t.Cleanup(a.Close)
	return a
}

func (x *pairRig) post(a *Harness, input string) board.Mark {
	x.t.Helper()
	data, err := a.Call(x.t.Context(), "board", input)
	pairCheck(x.t, err)
	var m board.Mark
	pairCheck(x.t, json.Unmarshal([]byte(data), &m))
	return m
}

func (x *pairRig) state() Registry {
	x.t.Helper()
	r, err := x.host.Snapshot()
	pairCheck(x.t, err)
	return r
}

func (x *pairRig) pair(a *Harness, peer string) *PairReview {
	x.t.Helper()
	q, err := a.ReviewExchange(peer)
	pairCheck(x.t, err)
	pairCheck(x.t, q.Confirm())
	return q
}

// allow gives kb an ordinary grant that paired cleanup must never touch.
func (x *pairRig) allow(k *Harness) {
	x.t.Helper()
	pairCheck(x.t, x.host.Listen("kb", k.client.m.id, &Participation{From: []string{"steward"}, Until: time.Now().Add(time.Minute), Remaining: 2}))
}

// pairProc finds the exact lease, including one that has since exited.
func pairProc(t *testing.T, r Registry, a *Harness) *Process {
	t.Helper()
	for i := range r.Processes {
		if r.Processes[i].ID == a.client.m.id {
			return &r.Processes[i]
		}
	}
	t.Fatal("missing process", a.client.m.name)
	return nil
}

func pairUnrelated(t *testing.T, r Registry, k *Harness) {
	t.Helper()
	if g := pairProc(t, r, k).Listening; g == nil || g.Exchange != nil || g.Remaining != 2 || len(g.From) != 1 || g.From[0] != "steward" {
		t.Fatal("unrelated grant changed", g)
	}
}

func TestPairLiveExchange(t *testing.T) {
	x := newPairRig(t)
	a, b, c := x.open("steward", "1111111111111111"), x.open("edda", "2222222222222222"), x.open("kb", "3333333333333333")
	pairCheck(t, a.SetWorking(true))
	x.post(a, `{"invite":{"actor":"edda","text":"Old invitation"}}`)
	pairCheck(t, a.SetWorking(false))
	q := x.pair(a, "edda")
	if wake, err := b.AdmitBoardTurn(); err != nil || wake != nil {
		t.Fatal("pre-review need admitted", wake, err)
	}

	// Steward and kb fill the team's two slots; admission defers without a debit.
	pairCheck(t, a.SetWorking(true))
	pairCheck(t, c.SetWorking(true))
	n := x.post(a, `{"invite":{"actor":"edda","text":"Current invitation"}}`)
	if wake, err := b.AdmitBoardTurn(); err != nil || wake != nil || pairProc(t, x.state(), b).Listening.Remaining != 1 {
		t.Fatal("busy team admitted or debited", wake, err)
	}
	pairCheck(t, c.SetWorking(false))
	wake, err := b.AdmitBoardTurn()
	pairCheck(t, err)
	if wake == nil || wake.Kind != "need" || wake.NeedID != n.NeedID || wake.Shell {
		t.Fatal("wrong peer admission", wake)
	}
	r := x.state()
	if pairProc(t, r, a).Listening.Exchange.NeedID != n.NeedID || pairProc(t, r, b).Listening.Exchange.NeedID != n.NeedID {
		t.Fatal("first admission did not pin both sides to its thread")
	}
	_, err = b.RunBoardTurn(t.Context(), wake, func(ctx context.Context) (string, error) {
		return b.Call(ctx, "board", fmt.Sprintf(`{"answer":{"id":%q,"text":"Checked"}}`, n.NeedID))
	})
	pairCheck(t, err)

	pairCheck(t, a.SetWorking(false))
	reply, err := a.AdmitBoardTurn()
	pairCheck(t, err)
	if reply == nil || reply.Kind != "answer" || reply.NeedID != n.NeedID || reply.Shell {
		t.Fatal("wrong continuation", reply)
	}
	_, err = a.RunBoardTurn(t.Context(), reply, func(context.Context) (string, error) { return "observed", nil })
	pairCheck(t, err)

	if q.Confirm() == nil {
		t.Fatal("confirmed review replayed")
	}
	r = x.state()
	for _, h := range []*Harness{a, b} {
		p := pairProc(t, r, h)
		if len(p.Wakes) != 1 || p.Wakes[0].State != "finished" || p.Working || p.Listening == nil || p.Listening.Remaining != 0 {
			t.Fatal("expected exactly one turn per side and no re-armed grant", h.client.m.name)
		}
	}
	for _, h := range []*Harness{a, b} {
		if again, err := h.AdmitBoardTurn(); err != nil || again != nil {
			t.Fatal("spent exchange admitted again", again, err)
		}
	}
}

func TestPairPausedAndStaleReview(t *testing.T) {
	x := newPairRig(t)
	a, b, k := x.open("steward", "1111111111111111"), x.open("edda", "2222222222222222"), x.open("kb", "3333333333333333")
	x.allow(k)
	q := x.pair(a, "edda")

	pairCheck(t, b.PauseParticipation())
	r := x.state()
	if pairProc(t, r, a).Listening != nil || pairProc(t, r, b).Listening != nil {
		t.Fatal("pausing one side left its counterpart armed")
	}
	pairUnrelated(t, r, k)
	if q.Confirm() == nil {
		t.Fatal("confirmed review re-enabled a paused exchange")
	}

	stale, err := a.ReviewExchange("edda")
	pairCheck(t, err)
	b.Close()
	replacement := x.open("edda", "4444444444444444")
	if stale.Confirm() == nil {
		t.Fatal("replacement inherited a stale review")
	}
	r = x.state()
	if pairProc(t, r, a).Listening != nil || pairProc(t, r, replacement).Listening != nil {
		t.Fatal("stale review granted a turn")
	}
	pairUnrelated(t, r, k)
}

func TestPairInterruptedPeerReleasesPins(t *testing.T) {
	x := newPairRig(t)
	a, b, k := x.open("steward", "1111111111111111"), x.open("edda", "2222222222222222"), x.open("kb", "3333333333333333")
	x.allow(k)
	x.pair(a, "edda")
	pairCheck(t, a.SetWorking(true))
	n := x.post(a, `{"invite":{"actor":"edda","text":"Check disconnect"}}`)
	pairCheck(t, a.SetWorking(false))
	wake, err := b.AdmitBoardTurn()
	pairCheck(t, err)
	if wake == nil || wake.NeedID != n.NeedID {
		t.Fatal("expected admitted peer turn", wake)
	}

	// Abrupt termination: the OS releases the lease; no Close, no receipt.
	pairCheck(t, b.client.lease.Close())
	passive, err := ReadStatus(x.host.home)
	pairCheck(t, err)
	for i, r := range []Registry{passive, x.state()} {
		p := pairProc(t, r, b)
		if p.Status != "exited" || p.Listening != nil || p.Working || len(p.Wakes) != 1 || p.Wakes[0].State != "interrupted" {
			t.Fatal("missing interrupted attempt", i)
		}
		if g := pairProc(t, r, a).Listening; g != nil {
			t.Fatal("surviving side kept its pin", i, g)
		}
		pairUnrelated(t, r, k)
	}

	replacement := x.open("edda", "5555555555555555")
	x.pair(a, "edda")
	if again, err := replacement.AdmitBoardTurn(); err != nil || again != nil || pairProc(t, x.state(), replacement).Listening.Remaining != 1 {
		t.Fatal("consumed turn revived for replacement", again, err)
	}
}
