package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

var errStopped = errors.New("stop requested")

// A private, empty marker belongs to a single reservation. The task owner
// cancels its own driver context, preserving provider cleanup and accounting.
// Polling one path avoids reading the entire registry per running task.
func (h *Host) stopPath(id string) string {
	return filepath.Join(h.home, id+".stop")
}

func (h *Host) watchStop(parent context.Context, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	path := h.stopPath(id)
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			if _, err := os.Lstat(path); err == nil {
				cancel(errStopped)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return ctx, func() {
		cancel(nil)
		_ = os.Remove(path)
	}
}

// StopID stops only the selected Actor's exact Process. An optional request
// ID must also match. Return the actual terminal status if completion wins.
// A caller timing out cannot assume that the task stopped.
func (h *Host) StopID(ctx context.Context, actor, id, request string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", errors.New("invalid_process_id")
	}
	var status string
	err := h.locked(func(r *Registry) error {
		p := r.live(actor, id)
		if p == nil || request != "" && p.RequestID != request {
			return errors.New("process_not_active")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p.RequestID == "" {
			if err := h.stop(r, actor, id); err != nil {
				return err
			}
			status = p.Status
			return nil
		}
		if !p.Stoppable {
			return errors.New("stop_unsupported")
		}
		f, err := os.OpenFile(h.stopPath(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		if err != nil {
			return errors.New("stop_unavailable")
		}
		return f.Close()
	})
	if err != nil || status != "" {
		return status, err
	}
	// The driver needs the registry lock to record its final result. 5
	// seconds covers the engine's 3-second grace and the 1-second wait for
	// its pipes. Past it the stop goes on and the answer says it is
	// unconfirmed.
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-wait.Done():
			return "", errors.New("stop_unconfirmed")
		case <-tick.C:
			r, err := Read(h.home)
			if err != nil {
				return "", errors.New("stop_unconfirmed")
			}
			for i := len(r.Processes) - 1; i >= 0; i-- {
				p := &r.Processes[i]
				if p.ID == id && p.Actor == actor && !p.active() {
					if p.Failure == "session_cleanup_failed" {
						return "", errors.New("stop_unconfirmed")
					}
					return p.Status, nil
				}
			}
		}
	}
}
