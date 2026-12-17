// A trusted terminal can pin a session to a single development copy.
// This grants no new tool to an ordinary session, application or peer.
// Satisfies: S2.7.4.
package runtime

import (
	"context"
	"errors"
	"slices"

	"manager/internal/driver"
	"manager/internal/shell"
)

type workChat struct {
	box     *Inbox
	address InboxAddress
	binding string
}

func (w *workChat) current() (shell.Config, string, error) {
	b := w.box
	var cfg shell.Config
	var peer string
	err := b.locked(w.address, func(r *Registry, _ mailbox) error {
		a := r.Actors[b.name]
		if !a.RunnerInstances || !slices.Contains(r.AccessFor(b.name).MCP["manager"], "shell") {
			return handoffUnavailable
		}
		var ok bool
		cfg, ok = driver.Shell(b.host.home, b.name, w.address.Project, w.address.WorkspaceID.scope(), a)
		if !ok || cfg.Binding() == "" || w.binding != "" && cfg.Binding() != w.binding {
			return handoffUnavailable
		}
		if _, ok := b.host.splitPeer(r, b.name, w.address.Project, cfg, w.address.WorkspaceID.scope()); ok {
			peer = cfg.Checkout.ReviewPeer
		}
		return nil
	})
	return cfg, peer, err
}

// WorkSession selects only a pre-authorized runner and project. A helper
// name is returned for display, not as permission to run it on every turn.
func (b *Inbox) WorkSession(address InboxAddress, id string) (*Session, string, error) {
	if !b.SupportsBoard() || address.Project == "" || !workspacePattern.MatchString(string(address.WorkspaceID)) {
		return nil, "", handoffUnavailable
	}
	w := &workChat{box: b, address: address}
	cfg, peer, err := w.current()
	if err != nil {
		return nil, "", err
	}
	w.binding = cfg.Binding()
	s, err := b.host.SessionAt(b.name, id, b.revision, b)
	if err != nil {
		return nil, "", err
	}
	s.work = w
	return s, peer, nil
}

// WorkPatch reads the current cumulative diff, not a model's description
// of it. Capture takes the shell writer lock and uses only sandboxed Git.
func (s *Session) WorkPatch(ctx context.Context) ([]byte, error) {
	if s.work == nil {
		return nil, handoffUnavailable
	}
	cfg, _, err := s.work.current()
	if err != nil {
		return nil, err
	}
	change, err := cfg.Capture(ctx)
	if err != nil {
		return nil, errors.New("copy unavailable or not opened yet")
	}
	if _, _, err = s.work.current(); err != nil {
		return nil, err
	}
	return change.Preview()
}
