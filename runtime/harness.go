package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"manager/agent"
	"manager/internal/board"
	"manager/internal/driver"
	"manager/internal/services"
)

// A harness login belongs to the operator, not to an application profile.
// This binding grants access only to the Actor's board and its own inbox.
// Never put the provider, chat, or host directory into the registry.
func (h *Host) inboxBinding(name string, a agent.Actor) string {
	if a.Agent.Driver != "harness" {
		return driver.InboxBinding(h.home, name, a)
	}
	data, _ := json.Marshal([]any{"harness-inbox-v1", name, a})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Harness is an exclusive terminal lease. The host chooses the Actor and
// workspace; neither a transcript nor a model can select a different one.
type Harness struct {
	client *Partner
	scope  string
	ctx    context.Context
}

var harnessID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (h *Host) OpenHarness(parent context.Context, name string, revision uint64, address InboxAddress, scope, session string) (*Harness, error) {
	return h.openHarness(parent, name, revision, address, scope, session, false)
}

// OpenBoardHarness holds an Actor identity without granting a native shell.
func (h *Host) OpenBoardHarness(parent context.Context, name string, revision uint64, address InboxAddress, scope, session string) (*Harness, error) {
	return h.openHarness(parent, name, revision, address, scope, session, true)
}

func (h *Host) openHarness(parent context.Context, name string, revision uint64, address InboxAddress, scope, session string, boardOnly bool) (*Harness, error) {
	if _, err := BoardAddress(address.Project, string(address.WorkspaceID)); err != nil || !board.ValidScope(scope) || !harnessID.MatchString(session) {
		return nil, unavailable
	}
	p, lease, err := h.beginClient(name, "harness", func(r *Registry, p *Process) error {
		if parent.Err() != nil || r.Revision != revision || boardNetworks(p.Access) == "" {
			return unavailable
		}
		// The direct harness has its own private usage ledger, not per-task
		// accounting. Never silently bypass a task budget we cannot enforce.
		if l := r.Limits; l != nil && (l.Cost != nil || l.Tokens != nil || l.Duration != "") {
			return errors.New("native harness supports team concurrency limits only")
		}
		p.Partner, p.Stoppable, p.BoardOnly, p.Pairable = true, true, boardOnly, true
		p.SessionID, p.Project, p.WorkspaceScope = session, address.Project, address.WorkspaceID.scope()
		p.InstanceID = (taskRequest{Project: address.Project, WorkspaceID: address.WorkspaceID}).instanceID(name, p.Definition)
		p.InboxBinding = h.inboxBinding(name, p.Definition)
		return nil
	})
	if err != nil {
		return nil, err
	}
	ctx, unwatch := h.watchStop(parent, p.ID)
	client := &Partner{m: messenger{host: h, name: name, id: p.ID}, lease: lease, stop: unwatch}
	for _, name := range []string{"list", "request"} {
		if slices.Contains(p.Access.MCP["manager"], name) && (!p.BoardOnly || name == "list") {
			client.tools = append(client.tools, name)
		}
	}
	return &Harness{client: client, scope: scope, ctx: ctx}, nil
}

func (a *Harness) Context() context.Context { return a.ctx }
func (a *Harness) Tools() []string          { return append([]string{"board"}, a.client.tools...) }
func (a *Harness) Close()                   { a.client.Close() }

// SetWorking admits one operator turn. Board turns use their own admission. Release
// the Board claim and capacity on every exit, including a failed submission.
func (a *Harness) SetWorking(working bool) error {
	m := a.client.m
	return m.host.locked(func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p == nil || p.Working == working || p.runningWake() != nil {
			return unavailable
		}
		if working {
			if a.ctx.Err() != nil || r.Revision != p.Revision || !same(p.Access, r.AccessFor(m.name)) {
				return unavailable
			}
			if reason := r.checkLimits(r.Limits, "", time.Now().UTC().Truncate(24*time.Hour)); reason != "" {
				return errors.New(reason)
			}
			if err := m.host.startBoard(r, p, a.scope); err != nil {
				return err
			}
		}
		p.Working = working
		if err := m.host.save(r); err != nil {
			return err
		}
		if !working {
			_, err := m.host.loadBoard(r, p.mailbox().board)
			return err
		}
		return nil
	})
}

// Board calls use an explicit read or contribution, not MCP middleware
// which can also deliver unrelated application inbox messages.
func (a *Harness) Call(ctx context.Context, tool, input string) (string, error) {
	if ctx.Err() != nil || a.ctx.Err() != nil {
		return "", unavailable
	}
	if tool != "board" {
		return a.client.Call(ctx, tool, input)
	}
	in, err := board.ParseContribution(input)
	if err != nil {
		return "", err
	}
	m := a.client.m
	m.observe(services.Observation{Tool: "manager.board"})
	out, err := m.Board(in)
	if err != nil {
		return "", err
	}
	n := len(out)
	m.observe(services.Observation{Result: &n})
	return out, nil
}
