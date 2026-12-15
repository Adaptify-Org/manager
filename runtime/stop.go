package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"manager/internal/driver"
	"manager/internal/shell"
)

var errStopped = errors.New("stop requested")

// errSenderEnded stops a reply because its sender's call ended. It is a
// stop like any other, and the reply's Process records that its sender's
// end, not the task, chose when it ended.
var errSenderEnded = fmt.Errorf("%w: its sender ended", errStopped)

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
// Manager process holds, with its Host and Process ID, until the run has
// ended.
var runs = struct {
	sync.Mutex
	dirs map[string]heldRun
}{dirs: make(map[string]heldRun)}

// heldRun is a run that a task of this Manager process holds.
type heldRun struct {
	host *Host
	id   string
}

// holdRun keeps a run's folder of groups in runs until the returned
// function is called at the run's end, which ends any command group its
// tool server left listed and removes the folder.
func (h *Host) holdRun(id string) func() {
	dir := h.groupsPath(id)
	runs.Lock()
	runs.dirs[dir] = heldRun{h, id}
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
// process that left its command's group are out of its reach. Before the
// signal it marks each reply to a message of those runs that is still
// active: its sender's end stopped it or kept Manager from writing its
// end. It waits at most markWait for the registry. A reply it could not
// mark keeps the fail-closed rule of every task.
// Satisfies: S1.13.1, F1.14.
func KillRunning() Killed {
	runs.Lock()
	defer runs.Unlock()
	for _, run := range runs.dirs {
		_ = run.host.markReplies(run.id)
	}
	k := Killed{Engines: driver.KillGroups()}
	for dir := range runs.dirs {
		servers, commands, running := shell.KillListed(dir)
		k.Servers, k.Commands, k.Running = k.Servers+servers, k.Commands+commands, k.Running+running
	}
	return k
}

// markWait bounds how long a forced stop waits for the registry to mark
// the replies it is about to kill: a lock held that long would hold up an
// operator who asked to end Manager at once.
const markWait = time.Second

// markReplies marks ended_by_sender on each reply to a message of the
// Process parent that the registry still shows active. That includes a
// reply whose engine had just finished and waited to write its end: the
// forced stop that follows keeps Manager from writing it. At most one
// model call's usage per marked reply goes uncounted. It takes the
// registry only if it is free within markWait.
func (h *Host) markReplies(parent string) error {
	end := time.Now().Add(markWait)
	for {
		err := h.withLock(syscall.LOCK_EX|syscall.LOCK_NB, func(r *Registry) error {
			marked := false
			for i := range r.Processes {
				p := &r.Processes[i]
				if p.active() && p.From != "" && p.ParentID == parent {
					p.EndedBySender, marked = true, true
				}
			}
			if !marked {
				return nil
			}
			return h.save(r)
		})
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(end) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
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
