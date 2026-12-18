package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"manager/agent"
)

// Verifies: F1.11, F1.12, F1.16, S2.7.6.
func TestPartnerActorCommunication(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "actor-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h, err := Open(dir, "/unused")
	if err != nil {
		t.Fatal(err)
	}
	team := agent.NewTeam()
	team.Roles["peer"] = agent.Role{Brief: "check work", Permissions: []string{"mcp.call"}}
	for _, network := range []string{"shared", "other"} {
		team.Networks[network] = agent.Network{Services: []string{"manager"}}
	}
	for _, name := range []string{"sender", "receiver", "hidden", "review", "observer"} {
		net := "shared"
		if name == "hidden" {
			net = "other"
		}
		tools := []string{"list", "send"}
		if name == "review" {
			tools = []string{"list", "request"}
		}
		if name == "observer" {
			tools = []string{"list"}
		}
		team.Identities[name] = struct{}{}
		team.Assignments[name] = []string{"peer"}
		team.Actors[name] = agent.Actor{Identity: name, Role: "peer", Agentfile: "Client", Networks: []string{net}, Agent: agent.Agentfile{Version: 1, Driver: "mcp", Permissions: []string{"mcp.call"}, MCP: map[string][]string{"manager": tools}}}
	}
	rev, err := h.Apply(agent.Compose{Version: 1, Team: team}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var calls atomic.Int32
	respond := func(ctx context.Context, from, body string) (string, error) {
		calls.Add(1)
		return "answer to " + from + ": " + body, nil
	}
	attach := func(name string) *Partner {
		t.Helper()
		p, err := h.AttachPartner(ctx, name, rev, respond)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	sender := attach("sender")
	defer sender.Close()
	receiver := attach("receiver")
	defer receiver.Close()
	hidden := attach("hidden")
	defer hidden.Close()
	review := attach("review")
	defer review.Close()
	observer := attach("observer")
	defer observer.Close()
	if _, _, err := h.messaging("receiver", receiver.m.id); err == nil {
		t.Fatal("allowed a second MCP attachment to the terminal process")
	}
	if _, err := h.AttachPartner(ctx, "receiver", rev, respond); err == nil {
		t.Fatal("second client took an Actor")
	}
	listing, err := sender.Call(ctx, "list", `{"role":"peer"}`)
	if err != nil || listing != `[{"actor":"receiver","role":"peer","brief":"check work"}]` {
		t.Fatal(listing, err)
	}
	const send = `{"actor":"receiver","message":"private question"}`
	for _, p := range []*Partner{hidden, observer, review, receiver} {
		if _, err := p.Call(ctx, "send", send); err == nil {
			t.Fatal("bypassed actor grants")
		}
	}
	if _, err := sender.Call(ctx, "shell", `{"command":"pwd"}`); err == nil {
		t.Fatal("exposed shell")
	}
	if _, err := sender.Call(ctx, "send", `{"actor":"hidden","actor":"receiver","message":"ambiguous"}`); err == nil {
		t.Fatal("ambiguous target")
	}
	if got, err := sender.Call(ctx, "send", send); err != nil || got != "answer to sender: private question" || calls.Load() != 1 {
		t.Fatal(got, err, calls.Load())
	}
	for _, decision := range []string{"deny", "once"} {
		done := make(chan string, 1)
		go func() {
			got, _ := review.Call(ctx, "request", `{"actor":"receiver","reason":"review","message":"private question"}`)
			done <- got
		}()
		var q Permission
		for q.ID == "" && ctx.Err() == nil {
			r, err := h.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range r.Permissions(false) {
				if p.State == "pending" {
					q = p
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		if q.Actor != "review" || q.Target != "receiver" || calls.Load() != 1 {
			t.Fatal("missing permission or sent early")
		}
		if _, err := h.Decide(q.ID, q.RequestID, decision, ""); err != nil {
			t.Fatal(err)
		}
		got := <-done
		if decision == "deny" && (!strings.Contains(got, "denied") || calls.Load() != 1) || decision == "once" && (got != "answer to review: private question" || calls.Load() != 2) {
			t.Fatal(got, calls.Load())
		}
	}
	receiver.Close()
	if got, err := sender.Call(ctx, "list", `{}`); err != nil || got != "[]" {
		t.Fatal(got, err)
	}
	if _, err := sender.Call(ctx, "send", send); err == nil {
		t.Fatal("reached disconnected actor")
	}
	if _, err := receiver.Call(ctx, "list", `{}`); err == nil {
		t.Fatal("expired sender")
	}
	replacement := attach("receiver")
	q, err := review.m.beginRequest(Permission{Tool: "manager.send", Target: "receiver", Reason: "review"})
	if err != nil {
		t.Fatal(err)
	}
	replacement.Close()
	started, ended := make(chan struct{}), make(chan struct{})
	next, err := h.AttachPartner(ctx, "receiver", rev, func(ctx context.Context, from, body string) (string, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return "", ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if _, err := h.Decide(q.ID, q.RequestID, "once", ""); err == nil {
		t.Fatal("replacement inherited a pending request")
	}
	callCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := sender.Call(callCtx, "send", send); done <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("missing incoming question")
	}
	stop()
	select {
	case <-ended:
	case <-ctx.Done():
		t.Fatal("reply not cancelled")
	}
	if err := <-done; err == nil {
		t.Fatal("accepted canceled reply")
	}
	b, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil || !json.Valid(b) || strings.Contains(string(b), "private question") || !strings.Contains(string(b), `"manager.send":3`) {
		t.Fatal("message persisted or missing accounting", err)
	}
}
