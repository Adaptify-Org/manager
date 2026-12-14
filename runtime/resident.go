package runtime

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"manager/internal/driver"
)

// Resident reports whether this Process supervises Docker Agent. A task
// has its own slot, stop marker, permission requests and usage record.
// Satisfies: S1.3.2.
func (p Process) Resident() bool {
	return p.RequestID == "" && p.Definition.Agent.ModelTask()
}

func (r Registry) worker(name string) *Process {
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := &r.Processes[i]
		if p.Actor == name && p.active() && p.RequestID == "" {
			return p
		}
	}
	return nil
}

func (r Registry) busy(name string) bool {
	for _, p := range r.Processes {
		if p.Actor == name && p.RequestID != "" && p.active() {
			return true
		}
	}
	return false
}

// Done releases an on-demand Agent only at the caller's explicit assignment
// boundary. The registry lock serializes this with admission and Stop.
func (h *Host) Done(name string) error {
	return h.locked(func(r *Registry) error {
		a, ok := r.Actors[name]
		if !ok || a.Lifetime() != "on-demand" {
			return errors.New("done requires an on-demand Actor")
		}
		if r.busy(name) {
			return errors.New("actor is working")
		}
		if p := r.worker(name); p != nil {
			return h.stopWorker(r, p, true)
		}
		return nil
	})
}

// Ordinary registrations still accept one-shot runs. Once explicitly
// started, an Actor wakes on new work until manually stopped. Never retry
// on a second engine if an attached Agent fails or the binding changes.
func (h *Host) attachAgent(r *Registry, name string, t *driver.Task) error {
	p := r.worker(name)
	if p == nil {
		if !r.Wake[name] {
			return nil
		}
		next, err := h.start(r, name)
		if err != nil {
			return errors.New("agent_unavailable")
		}
		p = &next
	}
	dir, err := h.exchange(p.ID, request{Op: "attach", Name: t.Binding()})
	if err != nil || dir == "" {
		return errors.New("agent_unavailable")
	}
	t.ResidentDir = dir
	return nil
}

// serveAgent owns the private service for as long as it is online. The
// readiness check and status commands send no model messages. Never expose
// the echo worker's send, skill, or call operations on this control socket.
func (h *Host) serveAgent(listener *net.UnixListener, p Process, lease *os.File) error {
	syscall.CloseOnExec(int(lease.Fd()))
	home, err := os.Getwd()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m := driver.MCP{Executable: exe, Args: []string{"__mcp", home, p.Actor, "."}, Tools: p.Access.MCP["manager"]}
	server, err := driver.Launch(home, p.Actor, p.Definition, m)
	if err != nil {
		return err
	}
	defer server.Close()
	go func() {
		<-server.Done
		listener.Close()
	}()
	since := time.Now()
	timeout, _ := time.ParseDuration(p.Definition.Timeout)
	var next time.Time
	if timeout > 0 {
		next = since.Add(timeout)
	}
	for {
		if err := listener.SetDeadline(next); err != nil {
			return err
		}
		conn, err := listener.Accept()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			var expired bool
			next, expired = h.expireIdle(p, since, timeout, server, lease)
			if expired {
				return nil
			}
			continue
		}
		if err != nil {
			return errors.New("agent exited")
		}
		if handleAgent(conn, p.ID, server) {
			return nil
		}
	}
}

func handleAgent(conn net.Conn, id string, server *driver.Resident) bool {
	defer conn.Close()
	if conn.SetDeadline(time.Now().Add(2*time.Second)) != nil {
		return false
	}
	var q request
	if json.NewDecoder(io.LimitReader(conn, 1024)).Decode(&q) != nil || q.ID != id {
		return false
	}
	var res reply
	switch q.Op {
	case "stop":
	case "ping":
		if !server.Healthy() {
			res.Error = "agent_unavailable"
		}
	case "attach":
		if q.Name != server.Binding || !server.Healthy() {
			res.Error = "agent_unavailable"
		} else {
			res.Text = server.Dir
		}
	default:
		res.Error = "use manager run for model tasks"
	}
	_ = json.NewEncoder(conn).Encode(res)
	return q.Op == "stop"
}

// Check expiry under the admission lock. A busy registry may be waiting
// for our control socket, so retry without blocking the listener. Only a
// completed request advances the deadline. Close before releasing the lock.
func (h *Host) expireIdle(p Process, since time.Time, timeout time.Duration, server *driver.Resident, lease *os.File) (time.Time, bool) {
	next := time.Now().Add(100 * time.Millisecond)
	expired := false
	_ = h.withLock(syscall.LOCK_EX|syscall.LOCK_NB, func(r *Registry) error {
		current := r.live(p.Actor, p.ID)
		if current == nil || current.Status != "running" || r.busy(p.Actor) {
			return nil
		}
		for _, turn := range r.Processes {
			if turn.Actor == p.Actor && turn.RequestID != "" && turn.Ended != nil && turn.Ended.After(since) {
				since = *turn.Ended
			}
		}
		next = since.Add(timeout)
		if time.Now().Before(next) {
			return nil
		}
		expired = true
		server.Close()
		lease.Close()
		current.finish("stopped")
		return h.save(r)
	})
	return next, expired
}
