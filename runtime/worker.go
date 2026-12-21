package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/services"
)

// The private socket carries one bounded request per connection. Only the
// worker decides whether a requested skill or tool is available.
// Satisfies: F1.4.
type request struct {
	ID   string
	Op   string
	Name string
	Text string
}

type reply struct {
	Text  string
	Error string
}

// A unix socket connects at once whatever the load, so a dial waits a
// second only to catch a worker that is gone.
func (h *Host) exchange(id string, q request) (string, error) {
	c, err := net.DialTimeout("unix", h.socket(id), time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	return exchangeOn(c, id, q)
}

// exchangeWait bounds one exchange with a worker. Its answers come from
// memory, so a live worker answers in milliseconds even on a busy machine,
// and the bound keeps a hung one from holding ps, stop or a sender. Opening
// a resident session waits on the engine as well.
const exchangeWait = 4 * time.Second

func exchangeOn(c net.Conn, id string, q request) (string, error) {
	wait := exchangeWait
	if q.Op == "session" {
		wait += driver.LocalWait
	}
	if err := c.SetDeadline(time.Now().Add(wait)); err != nil {
		return "", err
	}
	q.ID = id
	if err := json.NewEncoder(c).Encode(q); err != nil {
		return "", err
	}
	// A reply holds one message, skill or tool answer. 8 MiB is far above
	// any of them and stops a broken worker filling memory.
	var res reply
	if err := json.NewDecoder(io.LimitReader(c, 8<<20)).Decode(&res); err != nil {
		return "", err
	}
	if res.Error != "" {
		return "", errors.New(res.Error)
	}
	return res.Text, nil
}

func (h *Host) invoke(name string, q request) (string, error) {
	// Input has the bound of any request into Manager. A tool or skill
	// name is an identifier; 128 bytes holds any that a grant lists.
	if len(q.Text) > services.RequestLimit || len(q.Name) > 128 {
		return "", fmt.Errorf("input exceeds %d bytes or name exceeds 128 bytes", services.RequestLimit)
	}
	r, err := h.Snapshot()
	if err != nil {
		return "", err
	}
	p := r.Live(name)
	if p == nil || p.RequestID != "" {
		return "", fmt.Errorf("actor %q is not running", name)
	}
	return h.exchange(p.ID, q)
}

func (h *Host) Send(name, text string) (string, error) {
	return h.invoke(name, request{Op: "send", Text: text})
}
func (h *Host) Skill(name, skill string) (string, error) {
	return h.invoke(name, request{Op: "skill", Name: skill})
}
func (h *Host) Call(name, tool, text string) (string, error) {
	if operation, ok := strings.CutPrefix(tool, "manager."); ok {
		m, tools, err := h.messaging(name, "")
		if err != nil {
			return "", err
		}
		return services.CallManager(context.Background(), m, tools, operation, text)
	}
	return h.invoke(name, request{Op: "call", Name: tool, Text: text})
}

func handle(conn net.Conn, id string, access agent.Access) bool {
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(exchangeWait)); err != nil {
		return false
	}
	// A request carries one message or tool input of up to
	// services.RequestLimit, which JSON escaping can grow sixfold. The bound
	// stops a broken caller filling a worker's memory.
	var q request
	if err := json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(&q); err != nil || q.ID != id {
		return false
	}
	var res reply
	switch q.Op {
	case "ping", "stop":
	case "send":
		res.Text = q.Text
	case "skill":
		body, ok := access.Skills[q.Name]
		if !ok {
			res.Error = "skill unavailable to this Process"
		} else {
			res.Text = body
		}
	case "call":
		text, err := access.CallTool(q.Name, q.Text)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.Text = text
		}
	default:
		res.Error = "unsupported operation"
	}
	_ = json.NewEncoder(conn).Encode(res)
	return q.Op == "stop"
}

// ServeWorker is the child entrypoint. The parent holds the registry lock
// during startup, so read its atomically committed reservation without locking.
func ServeWorker(id string) error {
	lease := os.NewFile(3, "lease")
	if lease == nil {
		return errors.New("missing worker lease")
	}
	defer lease.Close()
	if _, err := lease.Stat(); err != nil {
		return err
	}
	h := Host{home: "."}
	r, err := h.read()
	if err != nil {
		return err
	}
	for _, p := range r.Processes {
		if p.ID != id || p.Status != "starting" {
			continue
		}
		bound, err := os.Stat(p.leaseName() + ".lease")
		if err != nil {
			return err
		}
		inherited, err := lease.Stat()
		if err != nil || !os.SameFile(inherited, bound) {
			return errors.New("invalid worker lease")
		}
		listener, err := net.Listen("unix", h.socket(id))
		if err != nil {
			return err
		}
		defer listener.Close()
		if p.Resident() {
			return h.serveAgent(listener.(*net.UnixListener), p, lease)
		}
		for {
			conn, err := listener.Accept()
			if err != nil {
				return err
			}
			if handle(conn, id, p.Access) {
				return nil
			}
		}
	}
	return errors.New("no pending reservation")
}
