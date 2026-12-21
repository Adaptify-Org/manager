package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"manager/internal/driver"
)

// Resident reports whether this Process supervises Docker Agent. A task
// has its own slot, stop marker, permission requests and usage record.
// Satisfies: S1.3.2.
func (p Process) Resident() bool {
	return p.RequestID == "" && p.Definition.Agent.Driver == "docker-agent"
}

func (r *Registry) markRunning(p *Process) {
	p.Status = "running"
	if p.Resident() {
		if r.Wake == nil {
			r.Wake = make(map[string]bool)
		}
		r.Wake[p.Actor] = true
	}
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
// on a second engine if an attached Agent fails or the binding changes. An
// Agent kept online serves only the Actor's own model on its account, so a
// task on another model or account runs in a process of its own.
func (h *Host) attachAgent(r *Registry, name string, t *driver.Task) error {
	if !t.OnDefault() {
		return nil
	}
	p := r.worker(name)
	if p == nil {
		// A wake flag left from an Agent kept online under an earlier profile
		// never wakes one for a profile that runs one process per task.
		if !r.Wake[name] || !t.Online() {
			return nil
		}
		next, err := h.start(r, name)
		if err != nil {
			return errors.New("agent_unavailable")
		}
		p = &next
	}
	dir, err := h.agentDir(p.ID, t.AgentBinding(p.Access.MCP["manager"]))
	if err != nil {
		return err
	}
	worker := p.ID
	t.ResidentDir = dir
	t.OpenTurn = func() (*driver.Turn, error) { return h.openTurn(worker, t.ProcessID) }
	return nil
}

func (h *Host) checkAgent(p Process) error {
	_, err := h.agentDir(p.ID, driver.ResidentBinding(h.home, p.Actor, p.Definition, p.Access.MCP["manager"]))
	return err
}

func (h *Host) agentDir(id, binding string) (string, error) {
	dir, err := h.exchange(id, request{Op: "attach", Name: binding})
	if err != nil && err.Error() == "agent_restart_required" {
		return "", errors.New("agent_restart_required")
	}
	if err != nil || dir == "" {
		return "", errors.New("agent_unavailable")
	}
	return dir, nil
}

// Keep one control connection open for the entire turn. If the task
// owner dies, EOF still tells the supervisor to delete the session.
func (h *Host) openTurn(worker, process string) (*driver.Turn, error) {
	c, err := net.DialTimeout("unix", h.socket(worker), time.Second)
	if err != nil {
		return nil, err
	}
	session, err := exchangeOn(c, worker, request{Op: "session", Name: process})
	if err != nil {
		c.Close()
		return nil, err
	}
	return &driver.Turn{ID: session, Close: func() error {
		defer c.Close()
		// Closing waits for the engine to end the session.
		if err := c.SetDeadline(time.Now().Add(exchangeWait + driver.LocalWait)); err != nil {
			return err
		}
		if err := c.(*net.UnixConn).CloseWrite(); err != nil {
			return err
		}
		var result reply
		if json.NewDecoder(io.LimitReader(c, 1024)).Decode(&result) != nil || result.Text != "closed" {
			return errors.New("session_cleanup_failed")
		}
		return nil
	}}, nil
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
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server, err := driver.Launch(ctx, home, p.Actor, p.Definition, m)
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
		if h.handleAgent(conn, p, server) {
			return nil
		}
	}
}

func (h *Host) handleAgent(conn net.Conn, p Process, server *driver.Resident) bool {
	var q request
	transferred := false
	defer func() {
		if !transferred {
			conn.Close()
		}
	}()
	// The request itself arrives at once; the bound keeps a stuck caller
	// from holding the supervisor's only listener.
	if conn.SetDeadline(time.Now().Add(2*time.Second)) != nil {
		return false
	}
	if json.NewDecoder(io.LimitReader(conn, 1024)).Decode(&q) != nil || q.ID != p.ID {
		return false
	}
	var res reply
	switch q.Op {
	case "stop":
	case "ping":
		if !server.Healthy() {
			res.Error = "agent_unavailable"
		}
	case "session":
		transferred = true
		go h.serveTurn(conn, p, q.Name, server)
		return false
	case "attach":
		if q.Name != server.Binding {
			res.Error = "agent_restart_required"
		} else if !server.Healthy() {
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

func (h *Host) serveTurn(conn net.Conn, worker Process, id string, server *driver.Resident) {
	defer conn.Close()
	r, err := h.read()
	if err != nil || !ValidProcessID(id) {
		return
	}
	p := r.live(worker.Actor, id)
	if p == nil || p.RequestID == "" || p.Status != "running" {
		return
	}
	// Opening waits on the engine, beyond the deadline of the request.
	if conn.SetDeadline(time.Now().Add(driver.LocalWait)) != nil {
		return
	}
	turn, err := server.OpenTurn(id)
	if err != nil {
		return
	}
	if json.NewEncoder(conn).Encode(reply{Text: turn.ID}) == nil && conn.SetDeadline(time.Time{}) == nil {
		var b [1]byte
		_, _ = conn.Read(b[:])
	}
	if turn.Close() == nil {
		// The owner waits for this answer; a second only covers a gone one.
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = json.NewEncoder(conn).Encode(reply{Text: "closed"})
	}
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
