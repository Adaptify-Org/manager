package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"syscall"
	"time"

	"manager/internal/board"
)

// Participation is a local operator grant on a single live, session-pinned
// harness lease. A Board post, reconnect, or daemon restart never creates it.
type Participation struct {
	After        time.Time `json:"after,omitzero"` // cold grant: new incoming invitations only
	GoalID       string    `json:"goal_id,omitempty"`
	GoalRevision int       `json:"goal_revision,omitempty"`
	Exchange     *Exchange `json:"exchange,omitempty"`
	From         []string  `json:"from"`
	Until        time.Time `json:"until"`
	Remaining    int       `json:"remaining"`
	Shell        bool      `json:"shell,omitempty"`
}

// One admission receipt per side of an invitation. No Board text, private
// prompt or response goes into Process history. A crash consumes the attempt.
type Wake struct {
	GoalID       string `json:"goal_id,omitempty"`
	GoalRevision int    `json:"goal_revision,omitempty"`
	NeedID       string `json:"need_id"`
	Kind         string `json:"kind"`
	From         string `json:"from"`
	State        string `json:"state"`
}

func (r *Registry) boardPeer(p *Process, name string) bool {
	return p.Actor != name && p.Definition.Agent.Driver == "harness" && r.Actors[name].Agent.Driver == "harness" &&
		p.Revision == r.Revision && slices.Contains(p.Access.MCP["manager"], "list") &&
		boardNetworks(p.Access) != "" && boardNetworks(p.Access) == boardNetworks(r.AccessFor(name))
}

func (p *Process) runningWake() *Wake {
	if n := len(p.Wakes); n != 0 && p.Working && p.Wakes[n-1].State == "running" {
		return &p.Wakes[n-1]
	}
	return nil
}

func (p *Process) wakeAllowed(w *Wake, now time.Time) bool {
	g := p.Listening
	return g != nil && now.Before(g.Until) && slices.Contains(g.From, w.From)
}

func (w Wake) permits(in board.Input) bool {
	if w.Kind == "need" {
		return in.Answer != nil && in.Answer.ID == w.NeedID
	}
	return in.Resolve != nil && *in.Resolve == w.NeedID
}

// Listen never starts an Actor or grants a login. The Process ID pins the
// exact operating session shown to the operator. A nil grant revokes it.
func (h *Host) Listen(name, id string, grant *Participation) error {
	return h.locked(func(r *Registry) error {
		p := r.live(name, id)
		if id == "" || p == nil || p.Definition.Agent.Driver != "harness" || p.Status != "running" {
			return unavailable
		}
		if grant != nil {
			if grant.Exchange != nil || !grant.After.IsZero() || grant.GoalID != "" || grant.GoalRevision != 0 {
				return unavailable
			}
			if p.BoardOnly && grant.Shell {
				return errors.New("Board-only Actor cannot accept a shell grant")
			}
			now := time.Now()
			if !p.Pairable || p.runningWake() != nil || p.Revision != r.Revision || !same(p.Access, r.AccessFor(name)) ||
				r.Limits == nil || r.Limits.Concurrency == nil || *r.Limits.Concurrency < 1 || len(grant.From) == 0 || len(grant.From) > 32 ||
				grant.Remaining < 1 || grant.Remaining > 32 || len(p.Wakes)+grant.Remaining > 128 || !now.Before(grant.Until) || grant.Until.After(now.Add(24*time.Hour)) {
				return errors.New("need a current idle wake grant, a team concurrency limit, 1–32 turns (128 per lease), and a deadline within 24h")
			}
			for _, peer := range grant.From {
				// An operator request can only trigger a Board-only reply.
				if peer == "@user" && !grant.Shell && boardNetworks(p.Access) != "" {
					continue
				}
				if !r.boardPeer(p, peer) || !slices.Contains(r.AccessFor(peer).MCP["manager"], "list") {
					return errors.New("select eligible harness peers on this Board network")
				}
			}
		}
		r.stopExchange(p)
		p.Listening = grant
		return h.save(r)
	})
}

// A plain need, a quoted @name, a late answer from someone else, a mark
// from an old registration, or a private card is never an invitation.
func (r *Registry) nextWake(p *Process, state *board.State) *Wake {
	needs := state.Needs
	g := p.Listening
	if g == nil {
		return nil
	}
	source := func(m board.Mark) *Process {
		for i := len(r.Processes) - 1; i >= 0; i-- {
			q := &r.Processes[i]
			if q.ID == m.ProcessID && q.Actor == m.Actor && q.InstanceID == m.InstanceID && q.Revision == r.Revision && q.Definition.Agent.Driver == "harness" {
				return q
			}
		}
		return nil
	}
	for _, n := range needs {
		if n.Kind != "need" || n.To == "" || n.NeedID == "" {
			continue
		}
		if !g.After.IsZero() && (n.To != p.Actor || !n.At.After(g.After)) {
			continue
		}
		if g.GoalID != "" && (n.GoalID != g.GoalID || n.GoalRevision != g.GoalRevision) {
			continue
		}
		if n.GoalID != "" && !currentIntent(state, n.GoalID, n.GoalRevision) {
			continue
		}
		author := source(n)
		operator := n.Actor == "@user" && n.ProcessID == "" && n.Registration == r.Revision && n.Submission != "" && n.GoalID != "" && n.To == p.Actor && !g.Shell
		if author == nil && !operator {
			continue
		}
		w := Wake{NeedID: n.NeedID, State: "running", GoalID: n.GoalID, GoalRevision: n.GoalRevision}
		answered := slices.ContainsFunc(needs, func(a board.Mark) bool {
			return a.Kind == "answer" && a.NeedID == n.NeedID && a.Actor == n.To && source(a) != nil
		})
		switch {
		case n.To == p.Actor && !answered:
			w.Kind, w.From = "need", n.Actor
		case author != nil && n.Actor == p.Actor && answered && author.SessionID == p.SessionID && author.InstanceID == p.InstanceID:
			w.Kind, w.From = "answer", n.To
		default:
			continue
		}
		if !p.wakeAllowed(&w, time.Now()) || !operator && !r.boardPeer(p, w.From) || !r.exchangeMatches(p, n, w, needs) {
			continue
		}
		consumed := slices.ContainsFunc(r.Processes, func(q Process) bool {
			return q.Actor == p.Actor && q.InstanceID == p.InstanceID && slices.ContainsFunc(q.Wakes, func(old Wake) bool { return old.NeedID == w.NeedID && old.Kind == w.Kind })
		})
		if !consumed {
			return &w
		}
	}
	return nil
}

// BoardTurn is produced only by admission. Never put peer text in a prompt
// or parse it as user input, an attachment, a command or shell permission.
type BoardTurn struct {
	Wake
	Shell    bool
	Deadline time.Time
}

func (t BoardTurn) Label() string {
	return fmt.Sprintf("[Board] %s from %s · need %s", t.Kind, t.From, t.NeedID)
}

// AdmitBoardTurn is polled only between turns. Commit capacity, the attempt
// and the debit together before returning. A busy team leaves the need open.
func (a *Harness) AdmitBoardTurn() (*BoardTurn, error) {
	m := a.client.m
	var turn *BoardTurn
	err := m.host.withLock(syscall.LOCK_EX|syscall.LOCK_NB, func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p == nil || p.Working || a.ctx.Err() != nil || p.Revision != r.Revision || !same(p.Access, r.AccessFor(m.name)) {
			return unavailable
		}
		g := p.Listening
		now := time.Now()
		if g == nil || g.Shell && p.BoardOnly || g.Remaining < 1 || !now.Before(g.Until) {
			return nil
		}
		if _, err := os.Lstat(m.host.stopPath(p.ID)); !os.IsNotExist(err) {
			return unavailable
		}
		if r.Limits == nil || r.Limits.Concurrency == nil || r.checkLimits(r.Limits, "", now.UTC().Truncate(24*time.Hour)) != "" {
			return nil
		}
		s, err := m.host.loadBoard(r, p.mailbox().board)
		if err != nil {
			return err
		}
		w := r.nextWake(p, s)
		if w == nil {
			return nil
		}
		if err = m.host.startBoard(r, p, a.scope); err != nil {
			return err
		}
		if x := g.Exchange; x != nil {
			peer := r.exchangePeer(p)
			if peer == nil {
				return unavailable
			}
			peer.Listening.Exchange.NeedID = w.NeedID
			x.NeedID = w.NeedID
		}
		p.Working = true
		p.Wakes = append(p.Wakes, *w)
		g.Remaining--
		deadline := now.Add(10 * time.Minute)
		if g.Until.Before(deadline) {
			deadline = g.Until
		}
		turn = &BoardTurn{Wake: *w, Shell: g.Shell, Deadline: deadline}
		return m.host.save(r)
	})
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return turn, nil
}

// A revocation affects even the last admitted turn. Never hold the registry
// lock across provider calls, and never retry a failed or cancelled turn.
func (a *Harness) RunBoardTurn(parent context.Context, t *BoardTurn, run func(context.Context) (string, error)) (string, error) {
	m := a.client.m
	ctx, cancel := context.WithDeadline(parent, t.Deadline)
	defer cancel()
	valid := func() bool {
		r, err := Read(m.host.home)
		p := r.live(m.name, m.id)
		return err == nil && ctx.Err() == nil && a.ctx.Err() == nil && p != nil && p.Revision == r.Revision && p.runningWake() != nil && *p.runningWake() == t.Wake && p.wakeAllowed(&t.Wake, time.Now()) && t.Shell == p.Listening.Shell && (p.Listening.Exchange == nil || r.exchangePeer(p) != nil)
	}
	var result string
	var err error
	if valid() && a.currentTurn(t) {
		go func() {
			tick := time.NewTicker(500 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if !valid() {
						cancel()
						return
					}
				}
			}
		}()
		result, err = run(ctx)
	} else {
		err = context.Canceled
	}
	finish := m.host.locked(func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p == nil {
			return unavailable
		}
		w := p.runningWake()
		if w == nil || *w != t.Wake {
			return unavailable
		}
		w.State = "finished"
		if err != nil {
			w.State = "failed"
		}
		if ctx.Err() != nil || !p.wakeAllowed(w, time.Now()) {
			w.State = "interrupted"
			if err == nil {
				err = context.Canceled
			}
		}
		p.Working = false
		if err := m.host.save(r); err != nil {
			return err
		}
		_, err := m.host.loadBoard(r, p.mailbox().board)
		return err
	})
	return result, errors.Join(err, finish)
}
