package runtime

import (
	"errors"
	"path/filepath"
	"slices"
	"time"

	"manager/internal/board"
)

// Exchange narrows two participation grants to one new invitation and its
// answer. Peer pins the other window, not just its reusable Actor name.
// A review is an operator capability, never exposed by the Board tool.
type Exchange struct {
	Peer   string    `json:"peer"`
	Kind   string    `json:"kind"`
	After  time.Time `json:"after"`
	NeedID string    `json:"need_id,omitempty"`
}

// PairReview is a short-lived local preview. Confirm rechecks *both* leases
// under the registry lock. Do not silently replace an existing permission.
// A review confirms at most once; consumed turns never re-arm it.
type PairReview struct {
	lease           *Harness
	actor, peer, id string
	until           time.Time
	confirmed       *bool // shared by copies; guarded by the registry lock
	goal            string
	revision        int
}

func (a *Harness) ReviewExchange(name string) (*PairReview, error) {
	m := a.client.m
	r, err := ReadStatus(m.host.home)
	if err != nil {
		return nil, err
	}
	peer := r.Live(name)
	if peer == nil {
		return nil, errors.New("open that Actor on this Board first")
	}
	q := &PairReview{confirmed: new(bool), lease: a, actor: m.name, peer: name, id: peer.ID, until: time.Now().UTC().Add(15 * time.Minute)}
	_, _, err = q.check(&r)
	if err != nil {
		return nil, err
	}
	return q, nil
}

func (q *PairReview) check(r *Registry) (*Process, *Process, error) {
	m := q.lease.client.m
	p, b := r.live(q.actor, m.id), r.live(q.peer, q.id)
	if q.lease.ctx.Err() != nil || p == nil || b == nil || !p.Pairable || !b.Pairable || !r.boardPeer(p, q.peer) || !r.boardPeer(b, q.actor) || p.mailbox().board == "" || p.mailbox().board != b.mailbox().board {
		return nil, nil, errors.New("need two current Actor windows on the same Board")
	}
	now := time.Now()
	if r.Limits == nil || r.Limits.Concurrency == nil || *r.Limits.Concurrency < 1 || !now.Before(q.until) {
		return nil, nil, errors.New("need a current review and a team concurrency limit")
	}
	for _, x := range []*Process{p, b} {
		if x.Status != "running" || x.Working || len(x.Wakes) >= 128 || !same(x.Access, r.AccessFor(x.Actor)) {
			return nil, nil, errors.New("need two idle, current windows with capacity")
		}
		if g := x.Listening; g != nil && g.Remaining > 0 && now.Before(g.Until) {
			return nil, nil, errors.New("already listening · pause the existing grant first")
		}
	}
	if q.goal != "" {
		state, err := board.Read(filepath.Join(m.host.home, p.mailbox().board))
		if err != nil || !currentIntent(state, q.goal, q.revision) {
			return nil, nil, errors.New("work changed · review again")
		}
	}
	return p, b, nil
}

func (q *PairReview) Until() time.Time { return q.until }

func (q *PairReview) Confirm() error {
	h := q.lease.client.m.host
	return h.locked(func(r *Registry) error {
		if *q.confirmed {
			return errors.New("review already confirmed · start a new review")
		}
		p, b, err := q.check(r)
		if err != nil {
			return err
		}
		after := time.Now().UTC()
		grant := func(peer *Process, kind string) *Participation {
			return &Participation{GoalID: q.goal, GoalRevision: q.revision, From: []string{peer.Actor}, Until: q.until, Remaining: 1, Exchange: &Exchange{Peer: peer.ID, Kind: kind, After: after}}
		}
		p.Listening, b.Listening = grant(b, "answer"), grant(p, "need")
		if err := h.save(r); err != nil {
			return err
		}
		*q.confirmed = true
		return nil
	})
}

// Neither side can outlive a closed, replaced or paused counterpart.
func (r *Registry) exchangePeer(p *Process) *Process {
	g := p.Listening
	if g == nil || g.Exchange == nil || len(g.From) != 1 {
		return nil
	}
	peer := r.live(g.From[0], g.Exchange.Peer)
	if peer == nil || peer.Listening == nil {
		return nil
	}
	x := peer.Listening.Exchange
	if x == nil || x.Peer != p.ID || x.Kind == g.Exchange.Kind || !x.After.Equal(g.Exchange.After) || x.NeedID != g.Exchange.NeedID {
		return nil
	}
	return peer
}

func (r *Registry) stopExchange(p *Process) {
	if peer := r.exchangePeer(p); peer != nil {
		peer.Listening = nil
	}
	p.Listening = nil
}

// Match only the first new invitation. Commit the selected ID with the
// first debit, so a second invitation cannot redirect the return turn.
func (r *Registry) exchangeMatches(p *Process, n board.Mark, w Wake, needs []board.Mark) bool {
	x := p.Listening.Exchange
	if x == nil {
		return true
	}
	peer := r.exchangePeer(p)
	if peer == nil || w.Kind != x.Kind || !n.At.After(x.After) || x.NeedID != "" && x.NeedID != n.NeedID {
		return false
	}
	if w.Kind == "need" {
		return n.ProcessID == peer.ID
	}
	return n.ProcessID == p.ID && slices.ContainsFunc(needs, func(a board.Mark) bool {
		return a.Kind == "answer" && a.NeedID == n.NeedID && a.ProcessID == peer.ID && a.Actor == peer.Actor
	})
}

func (a *Harness) PauseParticipation() error {
	m := a.client.m
	return m.host.Listen(m.name, m.id, nil)
}
