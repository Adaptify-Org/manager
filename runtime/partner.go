// Satisfies: F1.11, F1.12, S2.7.6.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"manager/internal/services"
)

// Partner is a foreground MCP client with an optional, explicitly accepted
// reply endpoint. It never acquires the personal shell or an Actor login.
type Partner struct {
	m        messenger
	tools    []string
	lease    *os.File
	listener net.Listener
	stop     context.CancelFunc
	done     sync.WaitGroup
	once     sync.Once
}

// PartnerTools is deliberately narrower than the general MCP client.
func (r Registry) PartnerTools(name string) []string {
	if r.Actors[name].Agent.Driver != "mcp" {
		return nil
	}
	var tools []string
	for _, tool := range []string{"list", "send", "request"} {
		if slices.Contains(r.AccessFor(name).MCP["manager"], tool) {
			tools = append(tools, tool)
		}
	}
	return tools
}

// AttachPartner reserves exactly the same Actor slot as `manager mcp`.
// A plain stdio client never becomes a recipient.
func (h *Host) AttachPartner(parent context.Context, name string, revision uint64, answer func(context.Context, string, string) (string, error)) (*Partner, error) {
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	ctx, cancel := context.WithCancel(parent)
	p := &Partner{stop: cancel}
	proc, lease, err := h.beginClient(name, "mcp", func(r *Registry, proc *Process) error {
		if r.Revision != revision {
			return unavailable
		}
		p.tools = r.PartnerTools(name)
		if len(p.tools) == 0 {
			return unavailable
		}
		proc.Partner = true
		if slices.Contains(p.tools, "send") {
			if answer == nil {
				return unavailable
			}
			l, err := net.Listen("unix", h.socket(proc.ID))
			if err != nil {
				return errors.New("cannot open Actor reply socket · check Manager home path length")
			}
			p.listener = l
		}
		return nil
	})
	if err != nil {
		cancel()
		if p.listener != nil {
			p.listener.Close()
		}
		return nil, err
	}
	p.lease = lease
	p.m = messenger{host: h, name: name, id: proc.ID}
	if p.listener != nil {
		p.done.Add(1)
		go func() {
			defer p.done.Done()
			for {
				conn, err := p.listener.Accept()
				if err != nil {
					return
				}
				p.receive(ctx, conn, answer)
			}
		}()
	}
	context.AfterFunc(ctx, p.Close)
	return p, nil
}

func (p *Partner) Close() {
	p.once.Do(func() {
		p.stop()
		if p.listener != nil {
			p.listener.Close()
			p.done.Wait()
		}
		_ = p.m.host.finishClient(p.m.name, p.m.id, false, nil)
		p.lease.Close()
	})
}

func (p *Partner) Call(ctx context.Context, tool, input string) (string, error) {
	if !slices.Contains(p.tools, tool) || !UniqueFields([]byte(input)) || ctx.Err() != nil {
		return "", unavailable
	}
	p.m.observe(services.Observation{Tool: "manager." + tool})
	result, err := services.CallManager(ctx, p.m, p.tools, tool, input)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", unavailable
	}
	n := len(result)
	p.m.observe(services.Observation{Result: &n})
	return result, nil
}

// The private socket is addressed to one live Process, never to an Actor
// name alone. Both sides recheck the registry before releasing a message.
type partnerQuestion struct{ Target, Sender, Process, Permission, Message string }

func (m messenger) askPartner(ctx context.Context, target *Process, message string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", m.host.socket(target.ID))
	if err != nil {
		return "", unavailable
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := json.NewEncoder(conn).Encode(partnerQuestion{target.ID, m.name, m.id, m.permission, message}); err != nil {
		return "", unavailable
	}
	var res reply
	if json.NewDecoder(io.LimitReader(conn, 512<<10)).Decode(&res) != nil || res.Error != "" || len(res.Text) > 65536 || strings.TrimSpace(res.Text) == "" {
		return "", unavailable
	}
	return res.Text, nil
}

func (p *Partner) receive(parent context.Context, conn net.Conn, answer func(context.Context, string, string) (string, error)) {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var q partnerQuestion
	conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	if json.NewDecoder(io.LimitReader(conn, 512<<10)).Decode(&q) != nil || q.Target != p.m.id || len(q.Message) > 65536 || strings.TrimSpace(q.Message) == "" || !ValidProcessID(q.Process) {
		return
	}
	conn.SetReadDeadline(time.Time{})
	go func() { var b [1]byte; conn.Read(b[:]); cancel() }()
	sender := messenger{host: p.m.host, name: q.Sender, id: q.Process, permission: q.Permission}
	if p.m.host.locked(func(r *Registry) error {
		if ctx.Err() != nil || p.m.sender(r) == nil || !sender.allowed(r, p.m.name) {
			return unavailable
		}
		if q.Permission != "" {
			sender.recordSend(r)
			return p.m.host.save(r)
		}
		return nil
	}) != nil {
		return
	}
	text, err := answer(ctx, q.Sender, q.Message)
	if err != nil || ctx.Err() != nil || len(text) > 65536 || strings.TrimSpace(text) == "" {
		return
	}
	r, err := p.m.host.Snapshot()
	if err != nil || p.m.sender(&r) == nil || sender.sender(&r) == nil {
		return
	}
	_ = json.NewEncoder(conn).Encode(reply{Text: text})
}
