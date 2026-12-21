package runtime

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"manager/agent"
	"manager/internal/board"
	"manager/internal/inbox"
	"manager/internal/volume"
)

var noBoard = errors.New("board_unavailable")

// BoardAddress checks the same explicit address used by the task envelope.
func BoardAddress(project, id string) (InboxAddress, error) {
	if !volume.ValidName(project) || !workspacePattern.MatchString(id) {
		return InboxAddress{}, errors.New("expected a project and 64 lowercase hex characters for workspace_id")
	}
	return InboxAddress{project, workspaceID(id)}, nil
}

type workScope string

func (s *workScope) UnmarshalJSON(data []byte) error {
	var scope string
	if *s != "" || json.Unmarshal(data, &scope) != nil || !board.ValidScope(scope) {
		return errors.New("invalid_scope")
	}
	*s = workScope(scope)
	return nil
}

// Matching sets avoid bridging two teams through a multi-network Actor.
// Satisfies: S1.7.3.
func boardNetworks(access agent.Access) string {
	tools := access.MCP["manager"]
	if len(access.Networks) == 0 || !slices.Contains(tools, "inbox") || !slices.Contains(tools, "board") {
		return ""
	}
	names := slices.Clone(access.Networks)
	slices.Sort(names)
	data, _ := json.Marshal(slices.Compact(names))
	return string(data)
}

func (p *Process) mailbox() mailbox {
	b := Inbox{name: p.Actor, binding: p.InboxBinding, networks: boardNetworks(p.Access)}
	return b.mailbox(p.Project, p.WorkspaceScope)
}

func (r *Registry) boardStatus(id string) (string, time.Time) {
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := &r.Processes[i]
		if p.ID == id {
			if p.Definition.Agent.Driver == "harness" && p.Status == "running" && !p.Working {
				// The terminal stays online, but it no longer holds work.
				return "succeeded", time.Now().UTC()
			}
			if p.Ended != nil {
				return p.Status, *p.Ended
			}
			return p.Status, p.Started
		}
	}
	return "", time.Time{}
}

// The registry is authoritative even when the previous command died
// between the board write and the registry commit. Caller holds its lock.
func (h *Host) loadBoard(r *Registry, file string) (*board.State, error) {
	if file == "" {
		return nil, noBoard
	}
	state, err := board.Read(filepath.Join(h.home, file))
	if err != nil {
		return nil, noBoard
	}
	changed := state.Reconcile(r.boardStatus)
	if changed && h.saveJSON(file, state) != nil {
		return nil, noBoard
	}
	return state, nil
}

func (h *Host) startBoard(r *Registry, p *Process, scope string) error {
	file := p.mailbox().board
	state, err := h.loadBoard(r, file)
	if err != nil || p.InboxBinding == "" {
		return noBoard
	}
	at := p.Started
	if p.Definition.Agent.Driver == "harness" {
		at = time.Now().UTC()
	}
	if err := state.Start(board.Mark{
		Actor: p.Actor, ProcessID: p.ID, InstanceID: p.InstanceID, At: at, Scope: scope,
	}); err != nil {
		return err
	}
	if h.saveJSON(file, state) != nil {
		return noBoard
	}
	return nil
}

func (h *Host) syncBoard(r *Registry, box mailbox, q *inbox.Queue) {
	if q.Board.Scope != "" && box.board != "" {
		if state, err := h.loadBoard(r, box.board); err == nil {
			box.replay(state, q)
		}
	}
}

// Pull changes only when the subscriber has an authorized reader. The
// cursor and message commit in the same private inbox write. Never open
// another Actor's inbox on behalf of a publisher.
func (box mailbox) replay(state *board.State, q *inbox.Queue) {
	state.Replay(box.actor, &q.Board, func(m board.Mark) bool {
		_, err := q.Notify(inbox.Message{ID: "board." + rand.Text(), Topic: "board", Body: m.Notification()}, m.At)
		return err == nil
	})
}

// SupportsBoard reports whether the pinned registration and binding
// allow the application to inspect this Actor's workspace board.
func (b *Inbox) SupportsBoard() bool { return b != nil && b.networks != "" }

// Board returns a snapshot, optionally watching one scope in this Actor's
// private inbox. Applications can never write a finding for an Actor.
func (b *Inbox) Board(address InboxAddress, watch *string) (board.View, error) {
	var view board.View
	err := b.locked(address, func(r *Registry, box mailbox) error {
		var err error
		view, err = b.host.boardView(r, box, "", board.Input{Watch: watch})
		return err
	})
	return view, err
}

func (h *Host) boardView(r *Registry, box mailbox, process string, in board.Input) (board.View, error) {
	state, err := h.loadBoard(r, box.board)
	if err != nil {
		return board.View{}, err
	}
	var view board.View
	err = h.withQueue(r, box, func(q *inbox.Queue) error {
		box.replay(state, q)
		var err error
		view, err = state.Inspect(process, &q.Board, in)
		return err
	})
	return view, err
}

// Board binds all reads and publications to this live direct Process.
// The board validates labels against the claim; the host supplies identity and destination.
func (m messenger) Board(in board.Input) (string, error) {
	var result any
	err := m.host.locked(func(r *Registry) error {
		p := m.sender(r)
		if p == nil || p.RequestID == "" || p.InboxBinding == "" ||
			p.InboxBinding != m.host.inboxBinding(m.name, p.Definition) {
			return noBoard
		}
		if in.Invite != nil && !r.boardPeer(p, in.Invite.Actor) {
			return noBoard
		}
		if w := p.runningWake(); w != nil {
			// An invitation never authorizes forwarding work, publishing
			// unrelated evidence or resolving another Actor's question.
			if !p.wakeAllowed(w, time.Now()) || !in.IsView() && !w.permits(in) {
				return noBoard
			}
		}
		box := p.mailbox()
		if in.IsView() {
			var err error
			view, err := m.host.boardView(r, box, p.ID, in)
			if w := p.runningWake(); w != nil {
				// An invited session only needs the selected question and
				// attributed replies. Do not feed unrelated Board activity.
				result = selectedThread(view, p.Actor, *w)
				return err
			}
			result = view
			return err
		}
		state, err := m.host.loadBoard(r, box.board)
		if err != nil {
			return err
		}
		result, err = state.Publish(p.ID, in)
		if err != nil {
			return err
		}
		if err := state.CheckSize(); err != nil && in.Resolve == nil && in.Drop == nil && in.Release == nil {
			return err
		}
		if m.host.saveJSON(box.board, state) != nil {
			return noBoard
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(result)
	return string(encoded), err
}

// OperatorNeed posts as the local operator, never as the Actor granting
// access to this board. Keep it off both the model and application MCP APIs.
// Satisfies: S1.7.4.
func (b *Inbox) OperatorNeed(address InboxAddress, scope string, in board.Input) (board.Mark, error) {
	return b.operatorMark(address, func(state *board.State) (board.Mark, error) { return state.Operator(scope, in) })
}

// OperatorGoal uses the same pinned board access as an operator question.
func (b *Inbox) OperatorGoal(address InboxAddress, action, target string, p board.Proposal) (board.Mark, error) {
	return b.operatorMark(address, func(state *board.State) (board.Mark, error) { return state.OperatorGoal(action, target, p) })
}

func (b *Inbox) operatorMark(address InboxAddress, change func(*board.State) (board.Mark, error)) (board.Mark, error) {
	var result board.Mark
	err := b.locked(address, func(r *Registry, box mailbox) error {
		state, err := b.host.loadBoard(r, box.board)
		if err != nil {
			return err
		}
		result, err = change(state)
		if err != nil {
			return err
		}
		if err := state.CheckSize(); err != nil && result.Kind != "forget" && result.Kind != "resolved" {
			return err
		}
		if b.host.saveJSON(box.board, state) != nil {
			return noBoard
		}
		return nil
	})
	return result, err
}

// BoardSnapshot is for passive terminal display. Recheck the pinned grants,
// but never replay notifications, change a watch or advance an inbox cursor.
func (b *Inbox) BoardSnapshot(address InboxAddress) (board.View, error) {
	return b.boardSnapshot(address, nil)
}

func (b *Inbox) boardSnapshot(address InboxAddress, questions *[]WorkQuestion) (board.View, error) {
	var v board.View
	err := b.locked(address, func(r *Registry, box mailbox) error {
		if box.board == "" {
			return noBoard
		}
		s, err := board.Read(filepath.Join(b.host.home, box.board))
		if err != nil {
			return noBoard
		}
		s.Reconcile(r.boardStatus)
		v, err = s.Inspect("", &board.Watch{}, board.Input{})
		if err == nil && questions != nil {
			*questions = b.questions(r, address, v.Needs)
		}
		return err
	})
	return v, err
}
