package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"manager/internal/driver"
	"manager/internal/shell"
)

var errStopped = errors.New("stop requested")

// A private, empty marker belongs to a single reservation. The task owner
// cancels its own driver context, preserving provider cleanup and accounting.
// Polling one path avoids reading the entire registry per running task.
func (h *Host) stopPath(id string) string {
	return filepath.Join(h.home, id+".stop")
}

// groupsPath is the folder where a Process's tool server lists itself and
// each command it runs in a process group of its own, beside the stop
// marker, where no development command may write.
func (h *Host) groupsPath(id string) string {
	return filepath.Join(h.home, id+".groups")
}

// runs holds the folder of groups of each Process whose run a task of this
// Manager process holds, until the run has ended.
var runs = struct {
	sync.Mutex
	dirs map[string]bool
}{dirs: make(map[string]bool)}

// holdRun keeps a run's folder of groups in runs until the returned
// function is called at the run's end, which ends any command group its
// tool server left listed and removes the folder.
func (h *Host) holdRun(id string) func() {
	dir := h.groupsPath(id)
	runs.Lock()
	runs.dirs[dir] = true
	runs.Unlock()
	return func() {
		runs.Lock()
		delete(runs.dirs, dir)
		runs.Unlock()
		shell.EndListed(dir)
	}
}

// Killed says what KillRunning ended: engine groups, Manager's tool
// servers and command groups that got SIGKILL, and the tool servers still
// running a second after theirs.
type Killed struct {
	Engines, Servers, Commands, Running int
}

// KillRunning ends at once, with SIGKILL, what every run of this Manager
// process has started: each engine's process group, Manager's tool server
// and every command group the tool server lists. It is for an operator who
// ends Manager before a turn has ended. A command inside a container and a
// process that left its command's group are out of its reach.
// Satisfies: S1.13.1.
func KillRunning() Killed {
	k := Killed{Engines: driver.KillGroups()}
	runs.Lock()
	defer runs.Unlock()
	for dir := range runs.dirs {
		servers, commands, running := shell.KillListed(dir)
		k.Servers, k.Commands, k.Running = k.Servers+servers, k.Commands+commands, k.Running+running
	}
	return k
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
