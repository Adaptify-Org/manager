package services

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// continuer answers continue in order and holds a list for the role "wait"
// until released.
type continuer struct {
	Messenger
	entered chan struct{}
	release chan struct{}
	results chan error
	calls   atomic.Int32
}

func (c *continuer) List(role string) ([]Peer, error) {
	if role == "wait" {
		c.entered <- struct{}{}
		<-c.release
	}
	return nil, nil
}

func (c *continuer) Continue(context.Context) error {
	c.calls.Add(1)
	return <-c.results
}

// A continue call refuses every other call from its start, a second
// continue too, and saves only once the calls already running end. A
// refusal lets the run go on; a success ends it for good.
// Verifies: F1.24.
func TestContinueHoldsTheRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	m := &continuer{entered: make(chan struct{}), release: make(chan struct{}), results: make(chan error, 2)}
	server, err := managerServer(m, []string{"list", "continue"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, transport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, transport, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "engine", Version: "1"}, nil).Connect(ctx, client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(name, role string) string {
		args := map[string]string{}
		if role != "" {
			args["role"] = role
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError || len(res.Content) != 1 {
			t.Error(name, err)
			return ""
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	held, first := make(chan string, 1), make(chan string, 1)
	go func() { held <- call("list", "wait") }()
	<-m.entered
	go func() { first <- call("continue", "") }()
	for call("list", "") != continueBusy {
		if ctx.Err() != nil {
			t.Fatal("continue refused nothing")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if call("continue", "") != continueBusy || m.calls.Load() != 0 {
		t.Fatal("a second continue ran, or the save did not wait for a running call")
	}
	m.results <- ErrNoNotes
	close(m.release)
	if <-held != "null" || <-first != continueNoNotes || call("list", "") != "null" {
		t.Fatal("a refused continue stopped the run")
	}
	m.results <- nil
	if call("continue", "") != continued || call("list", "") != runEnding || call("continue", "") != runEnding || m.calls.Load() != 2 {
		t.Fatal("the run went on after continue")
	}
}
