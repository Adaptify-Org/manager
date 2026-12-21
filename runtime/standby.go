package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"manager/internal/board"
	"manager/internal/privatejson"
)

// A standby is a revocable, single-use permission for an offline harness
// Actor to be opened by its own waiter when one named peer (or "@user")
// addresses a new need to it. The sidecar is a request, not a capability:
// only the live waiter holding the lease and the in-memory grant ID can act
// on it, and a restart, retry or transfer never resurrects it.

const (
	standbyUser   = "@user"
	standbyMaxFor = time.Hour
)

var (
	errStandbyGone = errors.New("standby cancelled, expired or invalidated")
	// ErrStandbyDeferred precedes admission. No debit or side effect occurred.
	ErrStandbyDeferred = errors.New("no eligible invitation or capacity")
)

type standbyRecord struct {
	GoalID       string    `json:"goal_id"`
	GoalRevision int       `json:"goal_revision"`
	Version      int       `json:"version"`
	ID           string    `json:"id"` // one-time grant, held in memory by the waiter
	Actor        string    `json:"actor"`
	Revision     uint64    `json:"revision"`
	Project      string    `json:"project"`
	Workspace    string    `json:"workspace"`
	From         string    `json:"from"`
	After        time.Time `json:"after"`
	Until        time.Time `json:"until"`
	Prior        int       `json:"prior"` // Process records for this Actor when armed
	Last         string    `json:"last,omitempty"`
}

// Standby is the waiter's handle. It is never serialized.
type Standby struct {
	host  *Host
	name  string
	grant standbyRecord
	addr  InboxAddress
	mu    sync.Mutex
	lease *os.File
}

func standbyLease(name string) string { return ".standby-" + name }
func standbyFile(name string) string  { return "standby-" + name + ".json" }

// Check the registered name before it reaches a filename.
func standbyName(r *Registry, name string) bool {
	a, ok := r.Actors[name]

	return ok && name != "" && len(name) <= 64 && filepath.Base(name) == name &&
		!strings.ContainsAny(name, "/\\.\x00") && a.Agent.Driver == "harness"
}

func standbyPrior(r *Registry, name string) (int, string) {
	n, last := 0, ""
	for _, p := range r.Processes {
		if p.Actor == name {
			n++
			last = p.ID
		}
	}
	return n, last
}

func standbyLimits(r *Registry) error {
	l := r.Limits
	if l == nil || l.Concurrency == nil || *l.Concurrency < 1 {
		return errors.New("standby needs a team concurrency limit")
	}
	if l.Cost != nil || l.Tokens != nil || l.Duration != "" {
		return errors.New("native harness supports team concurrency limits only")
	}
	return nil
}

// bind mirrors openHarness for a Board-only, non-pairable lease with one wake.
func (h *Host) standbyBind(p *Process, rec *standbyRecord, addr InboxAddress, session string) {
	p.Partner, p.Stoppable, p.BoardOnly, p.Pairable = true, true, true, false
	p.SessionID, p.Project, p.WorkspaceScope = session, addr.Project, addr.WorkspaceID.scope()
	p.InstanceID = (taskRequest{Project: addr.Project, WorkspaceID: addr.WorkspaceID}).instanceID(p.Actor, p.Definition)
	p.InboxBinding = h.inboxBinding(p.Actor, p.Definition)
	p.Listening = &Participation{From: []string{rec.From}, Until: rec.Until, Remaining: 1, After: rec.After, GoalID: rec.GoalID, GoalRevision: rec.GoalRevision}
}

// valid checks every field against the current registry. Caller holds the lock.
func (h *Host) standbyValid(r *Registry, rec *standbyRecord, now time.Time) (InboxAddress, error) {
	addr, err := BoardAddress(rec.Project, rec.Workspace)
	if err != nil || rec.Version != 1 || !idPattern.MatchString(rec.ID) || !standbyName(r, rec.Actor) {
		return addr, errStandbyGone
	}
	if rec.Revision != r.Revision || r.Live(rec.Actor) != nil {
		return addr, errors.New("standby revision changed or Actor is online")
	}
	if rec.After.IsZero() || !rec.After.Before(rec.Until) || rec.Until.After(rec.After.Add(standbyMaxFor)) || !now.Before(rec.Until) {
		return addr, errors.New("standby expired")
	}
	if n, last := standbyPrior(r, rec.Actor); n != rec.Prior || last != rec.Last {
		return addr, errors.New("standby replaced by a manual open")
	}
	if err := standbyLimits(r); err != nil {
		return addr, err
	}
	p := r.newProcess(rec.Actor)
	if boardNetworks(p.Access) == "" || len(p.Access.MCP["manager"]) == 0 {
		return addr, unavailable
	}
	if rec.From != standbyUser && (!r.boardPeer(&p, rec.From) || !slices.Contains(r.AccessFor(rec.From).MCP["manager"], "list")) {
		return addr, errors.New("select one eligible harness peer on this Board network, or @user")
	}
	h.standbyBind(&p, rec, addr, "")
	s, err := board.Read(filepath.Join(h.home, p.mailbox().board))
	if err != nil || !currentIntent(s, rec.GoalID, rec.GoalRevision) {
		return addr, errors.New("standby needs an open goal at the approved revision")
	}
	return addr, nil
}

// readStandby never follows a link or reads a shared or oversized file.
func (h *Host) readStandby(name string) (*standbyRecord, error) {
	path := filepath.Join(h.home, standbyFile(name))
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	rec, err := privatejson.Read[standbyRecord](path, 4096)
	if err != nil || rec.Actor != name {
		return nil, errStandbyGone
	}
	rec.After, rec.Until = rec.After.UTC(), rec.Until.UTC()
	return rec, nil
}

// waiting reports whether some live waiter holds the lease. Caller holds the lock.
func (h *Host) standbyWaiting(name string) (bool, error) {
	f, err := h.lease(standbyLease(name))
	if err != nil {
		return false, err
	}
	if f != nil {
		f.Close()
		return false, nil
	}
	return true, nil
}

func (h *Host) dropStandby(name string) error {
	if err := os.Remove(filepath.Join(h.home, standbyFile(name))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Standby arms a fresh waiter. A dead owner's sidecar is replaced, never reused.
func (h *Host) Standby(name string, revision uint64, addr InboxAddress, goal string, intent int, from string, until time.Time) (*Standby, error) {
	if _, err := BoardAddress(addr.Project, string(addr.WorkspaceID)); err != nil || from == "" {
		return nil, unavailable
	}
	now, until := time.Now().UTC(), until.UTC()
	if !now.Before(until) || until.After(now.Add(standbyMaxFor)) {
		return nil, errors.New("standby needs a deadline within 1h")
	}
	s := &Standby{host: h, name: name, addr: addr}
	err := h.locked(func(r *Registry) error {
		if !standbyName(r, name) || r.Revision != revision {
			return unavailable
		}
		now = time.Now().UTC()
		n, last := standbyPrior(r, name)
		rec := standbyRecord{GoalID: goal, GoalRevision: intent, Version: 1, ID: rand.Text(), Actor: name, Revision: r.Revision,
			Project: addr.Project, Workspace: string(addr.WorkspaceID), From: from,
			After: now, Until: until, Prior: n, Last: last}
		if _, err := h.standbyValid(r, &rec, now); err != nil {
			return err
		}
		lease, err := h.lease(standbyLease(name))
		if err != nil {
			return err
		}
		if lease == nil {
			return errors.New("a standby is already waiting for this Actor")
		}
		if err := h.saveJSON(standbyFile(name), rec); err != nil {
			lease.Close()
			return err
		}
		s.grant, s.lease = rec, lease
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// A passive status read must not create, trim or revoke a grant.
func (h *Host) StandbyStatus(name string) (from string, until time.Time, err error) {
	r, err := ReadStatus(h.home)
	if err != nil {
		return "", time.Time{}, err
	}
	rec, err := h.activeStandby(&r, name)
	if rec == nil || err != nil {
		return "", time.Time{}, err
	}
	return rec.From, rec.Until, nil
}

func (h *Host) activeStandby(r *Registry, name string) (*standbyRecord, error) {
	if !standbyName(r, name) {
		return nil, unavailable
	}
	rec, err := h.readStandby(name)
	if err != nil || rec == nil {
		return nil, err
	}
	if _, err = h.standbyValid(r, rec, time.Now().UTC()); err != nil {
		return nil, nil
	}
	f, err := os.OpenFile(filepath.Join(h.home, standbyLease(name)+".lease"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		return rec, nil
	}
	return nil, err
}

// PauseStandby revokes only a pending standby, even while its waiter holds the lease.
func (h *Host) PauseStandby(name string) error {
	return h.locked(func(r *Registry) error {
		if !standbyName(r, name) {
			return unavailable
		}
		rec, err := h.readStandby(name)
		if rec == nil && err == nil {
			return errors.New("no standby is waiting for this Actor")
		}
		live, lerr := h.standbyWaiting(name)
		if derr := h.dropStandby(name); derr != nil {
			return derr
		}
		if lerr != nil {
			return lerr
		}
		if err != nil || !live {
			return errors.New("no standby is waiting for this Actor")
		}
		return nil
	})
}

// check revalidates the waiter's own grant. Caller holds the registry lock.
func (s *Standby) check(r *Registry) (*standbyRecord, InboxAddress, error) {
	s.mu.Lock()
	held := s.lease != nil
	s.mu.Unlock()
	if !held {
		return nil, InboxAddress{}, errStandbyGone
	}
	rec, err := s.host.readStandby(s.name)
	if err != nil || rec == nil || *rec != s.grant {
		return nil, InboxAddress{}, errStandbyGone
	}
	if live, err := s.host.standbyWaiting(s.name); err != nil || !live {
		return nil, InboxAddress{}, errStandbyGone
	}
	addr, err := s.host.standbyValid(r, rec, time.Now().UTC())
	if err != nil || addr != s.addr {
		return nil, addr, errors.Join(errStandbyGone, err)
	}
	return rec, addr, nil
}

func standbyWake(r *Registry, p *Process, state *board.State) *Wake {
	if w := r.nextWake(p, state); w != nil && w.Kind == "need" && slices.Contains(p.Listening.From, w.From) {
		return w
	}
	return nil
}

// Pending polls for a new eligible invitation and team capacity. It never
// opens the Actor or consumes the need.
func (s *Standby) Pending() (bool, error) {
	var ok bool
	err := s.host.withLock(syscall.LOCK_EX|syscall.LOCK_NB, func(r *Registry) error {
		rec, addr, err := s.check(r)
		if err != nil {
			return err
		}
		if r.checkLimits(r.Limits, "", time.Now().UTC().Truncate(24*time.Hour)) != "" {
			return nil
		}
		p := r.newProcess(s.name)
		s.host.standbyBind(&p, rec, addr, "")
		state, err := s.host.loadBoard(r, p.mailbox().board)
		if errors.Is(err, noBoard) {
			return nil
		}
		if err != nil {
			return err
		}
		ok = standbyWake(r, &p, state) != nil
		return nil
	})
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return ok, err
}

// Activate opens the Board-only harness and admits exactly one turn in the
// same commit. The standby is consumed; a lost reply never rearms it.
func (s *Standby) Activate(ctx context.Context, session string) (*Harness, *BoardTurn, error) {
	if ctx.Err() != nil || !harnessID.MatchString(session) {
		return nil, nil, unavailable
	}
	h := s.host
	var turn *BoardTurn
	p, lease, err := h.beginClient(s.name, "harness", func(r *Registry, p *Process) error {
		rec, addr, err := s.check(r)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return unavailable
		}
		now := time.Now()
		if reason := r.checkLimits(r.Limits, "", now.UTC().Truncate(24*time.Hour)); reason != "" {
			return ErrStandbyDeferred
		}
		h.standbyBind(p, rec, addr, session)
		state, err := h.loadBoard(r, p.mailbox().board)
		if err != nil {
			return err
		}
		w := standbyWake(r, p, state)
		if w == nil {
			return ErrStandbyDeferred
		}
		if err := h.startBoard(r, p, "."); err != nil {
			return err
		}
		p.Working = true
		p.Wakes = append(p.Wakes, *w)
		p.Listening.Remaining = 0
		deadline := now.Add(10 * time.Minute)
		if rec.Until.Before(deadline) {
			deadline = rec.Until
		}
		turn = &BoardTurn{Wake: *w, Deadline: deadline}
		// Consumed. The new Process record also invalidates the pinned prior.
		_ = h.dropStandby(s.name)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	hctx, unwatch := h.watchStop(ctx, p.ID)
	client := &Partner{m: messenger{host: h, name: s.name, id: p.ID}, lease: lease, stop: unwatch}
	if slices.Contains(p.Access.MCP["manager"], "list") {
		client.tools = append(client.tools, "list")
	}
	return &Harness{client: client, scope: ".", ctx: hctx}, turn, nil
}

// Close removes only this waiter's own sidecar and releases its lease. Idempotent.
func (s *Standby) Close() {
	s.mu.Lock()
	lease := s.lease
	s.lease = nil
	s.mu.Unlock()
	if lease == nil {
		return
	}
	_ = s.host.locked(func(*Registry) error {
		if rec, err := s.host.readStandby(s.name); err == nil && rec != nil && rec.ID == s.grant.ID {
			return s.host.dropStandby(s.name)
		}
		return nil
	})
	lease.Close()
}

// Waiting is a read-only summary, not an activation handle. No workspace key,
// sidecar ID, provider or Board content is exposed in process status.
func (r Registry) Waiting(home, name string) *Participation {
	if home == "" || r.Live(name) != nil {
		return nil
	}
	rec, err := (&Host{home: home}).activeStandby(&r, name)
	if err != nil || rec == nil {
		return nil
	}
	return &Participation{From: []string{rec.From}, GoalID: rec.GoalID, GoalRevision: rec.GoalRevision, Until: rec.Until, After: rec.After, Remaining: 1}
}
