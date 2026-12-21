package runtime

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/services"
	"manager/internal/shell"
)

var idPattern = regexp.MustCompile("^[A-Z2-7]{26}$")

// workerWait bounds waiting for a worker to answer once started or to
// release its lease once stopped. A busy machine can delay a healthy
// worker by seconds, but the registry stays locked while Manager waits,
// so the bound stays short of holding every other command for long.
const workerWait = 15 * time.Second

// ValidProcessID reports whether the value is a full Manager Process ID.
func ValidProcessID(id string) bool { return idPattern.MatchString(id) }

// Process captures one start, including its original brief and effective access.
// The worker owns an inherited lock until exit. A PID is never used as proof
// of ownership or as the target of a stop request.
// The active Process carries an instance's workspace digest only until exit.
// Satisfies: F1.3, F2.4, S1.20.1, S1.20.2, S1.3.1.
type Process struct {
	Pairable        bool           `json:"pairable,omitempty"`   // supports pinned two-window Board grants
	BoardOnly       bool           `json:"board_only,omitempty"` // no native shell on this harness lease
	Listening       *Participation `json:"listening,omitempty"`  // applies only to this live lease
	Wakes           []Wake         `json:"board_turns,omitempty"`
	Working         bool           `json:"working,omitempty"` // an operator-owned harness is idle between turns
	Partner         bool           `json:"partner,omitempty"`
	TerminalBinding string         `json:"terminal_binding,omitempty"`
	Account         string         `json:"account,omitempty"`
	Model           string         `json:"model,omitempty"`
	AccountBinding  string         `json:"account_binding,omitempty"`
	Handoff         *handoff       `json:"handoff,omitempty"`
	InstanceID      string         `json:"instance_id,omitempty"`
	Stoppable       bool           `json:"stoppable,omitempty"`
	Project         string         `json:"project,omitempty"`
	WorkspaceScope  string         `json:"workspace_scope,omitempty"`
	InboxBinding    string         `json:"inbox_binding,omitempty"`
	Volumes         []string       `json:"volumes,omitempty"`
	Permissions     []Permission   `json:"permissions,omitempty"`
	// Operator binds a host shell to the folder and session of the
	// foreground command that started this run, until it ends.
	Operator *shell.Operator `json:"operator,omitempty"`
	// Copy is the regular development copy that this run's first shell
	// command kept behind its branch, if it did.
	Copy *services.Copy `json:"copy,omitempty"`

	ID         string        `json:"id"`
	Actor      string        `json:"actor"`
	Slot       int           `json:"slot,omitempty"`
	Revision   uint64        `json:"revision"`
	Status     string        `json:"status"`
	Started    time.Time     `json:"started"`
	Ended      *time.Time    `json:"ended,omitempty"`
	Deadline   *time.Time    `json:"deadline,omitempty"`
	Definition agent.Actor   `json:"definition"`
	Brief      string        `json:"brief"`
	Access     agent.Access  `json:"access"`
	Failure    string        `json:"failure,omitempty"`
	Cause      *driver.Cause `json:"cause,omitempty"`
	RequestID  string        `json:"request_id,omitempty"`
	BackendID  string        `json:"backend_id,omitempty"`
	Connection string        `json:"connection,omitempty"`
	From       string        `json:"from,omitempty"`
	ParentID   string        `json:"parent_id,omitempty"`
	SessionID  string        `json:"session_id,omitempty"`
	Usage      *driver.Usage `json:"usage,omitempty"`

	// ToolFailures holds, while the Process runs, the word its tool server
	// recorded for each of its first failed calls, by the call's keys:
	// an id or a digest, never the arguments.
	ToolFailures map[string]string `json:"tool_failures,omitempty"`

	// Thread names, for a reply to a message from the Actor From, the copy
	// a teammate with a shell works in: the same thread continues it.
	Thread string `json:"thread,omitempty"`

	// EndedBySender records that its sender's end stopped this reply or
	// kept Manager from writing its end. The stop path marks it when the
	// sender's call ends. A forced stop marks every reply still active just
	// before it kills the run, so also one whose engine had finished and
	// waited to write its end. Only such a reply counts its measured usage
	// alone against its daily limits, and at most one model call's usage
	// per marked reply goes uncounted.
	EndedBySender bool `json:"ended_by_sender,omitempty"`
}

func (p Process) active() bool { return p.Status == "running" || p.Status == "starting" }

func (r Registry) newProcess(name string) Process {
	a := r.Actors[name]
	return Process{
		ID: rand.Text(), Actor: name, Revision: r.Revision,
		Started: time.Now().UTC(), Status: "starting",
		Definition: a, Brief: r.Roles[a.Role].Brief, Access: r.AccessFor(name),
	}
}

// ResolvedModel keeps old history readable and the registered definition
// intact when a request picks another model.
// Satisfies: S1.20.3.
func (p Process) ResolvedModel() string {
	if p.Model != "" {
		return p.Model
	}
	return p.Definition.Agent.Model
}

func (p *Process) finish(status string) {
	p.Listening = nil
	if w := p.runningWake(); w != nil {
		w.State = "interrupted"
	}
	p.Working = false
	p.AccountBinding = ""
	p.TerminalBinding = ""
	p.Stoppable = false
	p.Volumes = nil
	p.WorkspaceScope = ""
	if p.Handoff != nil {
		p.Handoff.Binding = ""
	}
	p.InboxBinding = ""
	p.Operator = nil
	p.Deadline = nil
	p.ToolFailures = nil
	now := time.Now().UTC()
	p.Status, p.Ended = status, &now
	p.expirePermissions(now)
}

// Slot zero keeps the original lease name. Actor names cannot contain dots.
// Satisfies: F1.15.
func (p Process) leaseName() string {
	if p.Resident() {
		return p.Actor + ".agent"
	}
	if p.Slot == 0 {
		return p.Actor
	}
	return fmt.Sprintf("%s.%d", p.Actor, p.Slot)
}

// Each slot has a stable lease, separate from the registry lock. The
// parent and worker share a file description across exec. Never unlock the
// parent's copy explicitly, since that would also release the worker's lock.
func (h *Host) lease(name string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(h.home, name+".lease"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return f, nil
}

func (h *Host) socket(id string) string { return filepath.Join(h.home, id+".sock") }

func (h *Host) recover(r *Registry) error {
	changed := false
	for i := range r.Processes {
		p := &r.Processes[i]
		if !p.active() {
			continue
		}
		lease, err := h.lease(p.leaseName())
		if err != nil {
			return err
		}
		if lease != nil {
			lease.Close()
			// Release the pinned counterpart before finish clears our side.
			r.stopExchange(p)
			p.finish("exited")
			_ = os.Remove(h.socket(p.ID))
			_ = os.Remove(h.stopPath(p.ID))
			// What a Manager that ended without its cleanup left listed:
			// command groups and teammates' engines whose leaders are still
			// the processes their entries name by start time.
			shell.EndListed(h.groupsPath(p.ID))
			changed = true
		} else if p.Status == "starting" {
			if _, err := h.exchange(p.ID, request{Op: "ping"}); err == nil {
				r.markRunning(p)
				changed = true
			}
		}
	}
	// The folders gates left go once their groups were ended, here or by
	// an earlier recovery, a reply's with its sender's, and never one a
	// running gate uses. The sweep runs on every recovery, not only one
	// that ends a Process: one that another Manager's gate kept from its
	// folders is retried by the next, though nothing more was abandoned.
	shell.SweepGates(h.home)
	if changed {
		return h.save(r)
	}
	return nil
}

// Up applies one revision, then tries each requested start under the same
// registry lock. A failed launch leaves other workers and registrations intact.
func (h *Host) Up(c agent.Compose, expected *uint64) ([]Process, error) {
	live, _, err := h.UpTracking(c, expected)
	return live, err
}

// UpTracking also reports exactly which workers this call launched. The
// caller can stop those workers on exit without touching reused Processes.
func (h *Host) UpTracking(c agent.Compose, expected *uint64) ([]Process, []Process, error) {
	var started, owned []Process
	err := h.locked(func(r *Registry) error {
		if err := h.apply(r, c, expected); err != nil {
			return err
		}
		var problems []error
		for _, name := range c.Start {
			existing := r.Live(name) != nil
			p, err := h.start(r, name)
			if err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", name, err))
				continue
			}
			started = append(started, p)
			if !existing {
				owned = append(owned, p)
			}
		}
		return errors.Join(problems...)
	})
	return started, owned, err
}

// Start runs a registered Actor using its saved definition.
func (h *Host) Start(name string) (Process, error) {
	var p Process
	err := h.locked(func(r *Registry) error {
		var err error
		p, err = h.start(r, name)
		return err
	})
	return p, err
}

func (h *Host) start(r *Registry, name string) (Process, error) {
	a, ok := r.Actors[name]
	if !ok {
		return Process{}, fmt.Errorf("unknown actor %q", name)
	}
	if a.Agent.Driver != "echo" && a.Agent.Driver != "docker-agent" {
		if a.Agent.Driver == "harness" {
			return Process{}, fmt.Errorf("use manager actor for %s", name)
		}
		if a.Agent.Driver == "mcp" {
			return Process{}, fmt.Errorf("use manager mcp for %s", name)
		}
		return Process{}, fmt.Errorf("use manager run for %s", name)
	}
	if p := r.worker(name); p != nil {
		if p.Resident() {
			if err := h.checkAgent(*p); err != nil {
				return *p, err
			}
			return *p, nil
		}
		if _, err := h.exchange(p.ID, request{Op: "ping"}); err != nil {
			return *p, fmt.Errorf("worker holds its lease but is unreachable: %w", err)
		}
		return *p, nil
	}
	if r.Live(name) != nil {
		return Process{}, errors.New("actor is running a task")
	}
	if a.Agent.ModelTask() && !driver.Permits(h.home, name, a) {
		return Process{}, errors.New("model connection unavailable, check manager ps --check")
	}
	if err := driver.StayOnline(h.home, name, a); a.Agent.ModelTask() && err != nil {
		return Process{}, err
	}
	p := r.newProcess(name)
	lease, err := h.lease(p.leaseName())
	if err != nil {
		return Process{}, err
	}
	if lease == nil {
		return Process{}, errors.New("worker holds a lease, refusing duplicate start")
	}
	// macOS holds a unix socket path in 104 bytes, its sockaddr_un.
	if len(h.socket(p.ID)) >= 104 {
		lease.Close()
		return Process{}, errors.New("socket path too long, choose a shorter MANAGER_HOME")
	}
	r.Processes = append(r.Processes, p)
	current := &r.Processes[len(r.Processes)-1]
	if err := h.save(r); err != nil {
		lease.Close()
		r.Processes = r.Processes[:len(r.Processes)-1]
		return Process{}, err
	}
	cmd := exec.Command(h.executable, "__worker", p.ID)
	cmd.Dir = h.home
	cmd.Env = []string{}
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	cmd.ExtraFiles = []*os.File{lease}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	lease.Close()
	if err == nil {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		// A worker answers once its process has started, which a busy
		// machine can delay by seconds. The wait ends at once if it exits.
		deadline := time.Now().Add(workerWait)
		for {
			if _, e := h.exchange(p.ID, request{Op: "ping"}); e == nil {
				r.markRunning(current)
				return *current, h.save(r)
			}
			if time.Now().After(deadline) {
				return *current, errors.New("worker readiness unknown, reservation retained")
			}
			select {
			case e := <-done:
				err = fmt.Errorf("worker exited before readiness: %v: %s", e, diagnostics.String())
			case <-time.After(15 * time.Millisecond):
				continue
			}
			break
		}
	}
	current.finish("failed")
	current.Failure = err.Error()
	return *current, errors.Join(err, h.save(r))
}

// Stop waits for the worker to release its lease before recording a stop.
func (h *Host) Stop(name string) error {
	return h.StopProcess(name, "")
}

// StopProcess leaves any newer replacement running when an ID is supplied.
func (h *Host) StopProcess(name, id string) error {
	return h.locked(func(r *Registry) error { return h.stop(r, name, id) })
}

func (h *Host) stop(r *Registry, name, id string) error {
	if _, ok := r.Actors[name]; !ok {
		return fmt.Errorf("unknown actor %q", name)
	}
	p := r.live(name, id)
	if p == nil && id == "" && r.Wake[name] {
		delete(r.Wake, name)
		return h.save(r)
	}
	if p == nil {
		return nil
	}
	if p.RequestID != "" {
		if p.Stoppable {
			return fmt.Errorf("foreground task %s is active, wait for it or run manager stop %s", p.ID, p.ID)
		}
		return fmt.Errorf("foreground task %s is active, interrupt its caller", p.ID)
	}
	return h.stopWorker(r, p, false)
}

func (h *Host) stopWorker(r *Registry, p *Process, wake bool) error {
	if r.busy(p.Actor) {
		return errors.New("actor is working, stop its active request first")
	}
	if _, err := h.exchange(p.ID, request{Op: "stop"}); err != nil {
		return err
	}
	deadline := time.Now().Add(workerWait)
	for time.Now().Before(deadline) {
		f, err := h.lease(p.leaseName())
		if err != nil {
			return err
		}
		if f != nil {
			f.Close()
			p.finish("stopped")
			if !wake {
				delete(r.Wake, p.Actor)
			}
			return h.save(r)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("stop not confirmed, reservation retained")
}

// Restart stops the current Process and launches the registered definition
// under one lock so another caller cannot slip in between both operations.
func (h *Host) Restart(name string) (Process, error) {
	var p Process
	err := h.locked(func(r *Registry) error {
		if err := h.stop(r, name, ""); err != nil {
			return err
		}
		var err error
		p, err = h.start(r, name)
		return err
	})
	return p, err
}

// Down stops this project's live workers and retains registrations and history.
func (h *Host) Down() ([]string, error) {
	var stopped []string
	err := h.locked(func(r *Registry) error {
		var problems []error
		for name := range r.Wake {
			if r.Live(name) == nil {
				if err := h.stop(r, name, ""); err != nil {
					problems = append(problems, err)
				}
			}
		}
		for i := range r.Processes {
			p := &r.Processes[i]
			if !p.active() {
				continue
			}
			if err := h.stop(r, p.Actor, p.ID); err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", p.Actor, err))
				continue
			}
			stopped = append(stopped, p.Actor)
		}
		return errors.Join(problems...)
	})
	return stopped, err
}
