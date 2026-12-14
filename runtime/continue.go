package runtime

import (
	"context"
	"errors"
	"slices"
	"time"

	"manager/internal/driver"
	"manager/internal/services"
)

// Continue saves /work now and confirms that the save holds notes before it
// records that the task goes on in a fresh run. A refusal records nothing.
// Satisfies: F1.24.
func (m messenger) Continue(ctx context.Context) error {
	r, err := m.host.Snapshot()
	if err != nil {
		return unavailable
	}
	p := m.sender(&r)
	if p == nil || p.RequestID == "" || m.scratch == nil || !m.binding.Notebook() {
		return unavailable
	}
	if config, ok := p.shellBinding(m.host.home); !ok || config != m.binding {
		return unavailable
	}
	if p.Usage != nil && p.Usage.ModelRuns >= services.MaxRuns {
		return services.ErrLastRun
	}
	if err := m.scratch.Save(ctx, m.binding); err != nil {
		return err
	}
	if !m.binding.HasNotes() {
		return services.ErrNoNotes
	}
	return m.host.locked(func(r *Registry) error {
		p := m.sender(r)
		if p == nil || p.RequestID == "" {
			return unavailable
		}
		p.Continuing = true
		return m.host.save(r)
	})
}

// next runs between two runs of one task. Only a recorded continue starts
// a fresh run. The daily limits are checked again as at admission, with
// this task's usage so far counted as if it had completed.
func (h *Host) next(name, id string, task *driver.Task) func() (bool, error) {
	return func() (bool, error) {
		more, failure := false, error(nil)
		err := h.locked(func(r *Registry) error {
			p := r.live(name, id)
			if p == nil || !p.Continuing {
				return nil
			}
			p.Continuing = false
			own := *task.Usage
			own.Partial = false
			check := *r
			check.Processes = slices.Clone(r.Processes)
			for i := range check.Processes {
				if check.Processes[i].ID == id {
					check.Processes[i].Status, check.Processes[i].Usage = "succeeded", &own
				}
			}
			if reason := check.limit(name, time.Now()); reason != "" {
				failure = errors.New(reason)
			} else {
				more, task.Usage.ModelRuns = true, max(task.Usage.ModelRuns, 1)+1
				if p.Usage != nil {
					p.Usage.ModelRuns, p.Usage.ContextTokens = task.Usage.ModelRuns, nil
				}
			}
			return h.save(r)
		})
		if err != nil {
			return false, errors.New("registry_unavailable")
		}
		return more, failure
	}
}
