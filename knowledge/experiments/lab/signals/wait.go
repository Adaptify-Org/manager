package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"manager/agent"
	"manager/internal/inbox"
	"manager/runtime"
)

// The runtime checks Done on entering the wait loop after seeing no work.
// Synchronize the write there rather than assuming a sleep was long enough.
type waitContext struct {
	context.Context
	once    sync.Once
	started chan struct{}
}

func (w *waitContext) Done() <-chan struct{} {
	w.once.Do(func() { close(w.started) })
	return w.Context.Done()
}

type delivery struct {
	Ready        int  `json:"ready"`
	OtherPending int  `json:"otherPending"`
	Processes    int  `json:"processes"`
	SamePointer  bool `json:"samePointer"`
}

// Only a temporary private runtime and dummy connection. The installed
// registry, actual provider clients and user login are not used.
func wake(message inbox.Message) delivery {
	home, err := os.MkdirTemp("", "manager-wake-")
	must(err)
	defer os.RemoveAll(home)
	home, err = filepath.Abs(home)
	must(err)
	team := agent.NewTeam()
	team.Identities["reader"] = struct{}{}
	team.Assignments["reader"] = []string{"observe"}
	team.Roles["observe"] = agent.Role{Brief: "Read project evidence", Permissions: []string{"mcp.call"}}
	team.Networks["lab"] = agent.Network{Services: []string{"manager"}}
	team.Actors["reader"] = agent.Actor{Identity: "reader", Role: "observe", Agentfile: "Reader", Connection: "local", Networks: []string{"lab"}, Agent: agent.Agentfile{Version: 1, Driver: "codex-cli", Model: "openai/gpt-6.3-astra", Permissions: []string{"mcp.call"}, MCP: map[string][]string{"manager": {"inbox"}}}}
	cfg := fmt.Sprintf(`version: 1
connections:
  local:
    actor: reader
    identity: reader
    role: observe
    driver: codex-cli
    model: openai/gpt-6.3-astra
    executable: /usr/bin/false
    config_dir: %q
    networks: [lab]
    mcp: {manager: [inbox]}
`, home)
	must(os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(cfg), 0600))
	h, err := runtime.Open(home, "/unused")
	must(err)
	_, err = h.Apply(agent.Compose{Version: 1, Team: team}, nil)
	must(err)
	r, err := h.Snapshot()
	must(err)
	box := h.OpenInbox(&r, "reader")
	if box == nil {
		panic("no fixture inbox")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wait := &waitContext{Context: ctx, started: make(chan struct{})}
	addr := runtime.InboxAddress{Project: "lab"}
	type result struct {
		status inbox.Status
		err    error
	}
	done := make(chan result, 1)
	go func() {
		s, err := box.Watch(wait, addr, &inbox.Watch{Topic: "knowledge", Count: 1}, 3*time.Second)
		done <- result{s, err}
	}()
	select {
	case got := <-done:
		must(got.err)
		panic("watch returned before signal")
	case <-ctx.Done():
		panic("watch never started")
	case <-wait.started:
	}
	_, _, err = box.Notify(addr, message)
	must(err)
	got := <-done
	must(got.err)
	other, err := box.Watch(ctx, runtime.InboxAddress{Project: "control"}, nil, 0)
	must(err)
	same := false
	must(box.Update(addr, func(q *inbox.Queue) error {
		_, ms := q.Inspect(time.Now(), false)
		same = len(ms) == 1 && ms[0] == message
		return nil
	}))
	r, err = h.Snapshot()
	must(err)
	return delivery{got.status.Ready, other.Pending, len(r.Processes), same}
}
