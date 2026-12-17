package services

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type workflowShell struct {
	Messenger
	feedback bool
}

func (workflowShell) List(string) ([]Peer, error)                   { return nil, nil }
func (workflowShell) PersistentShell() bool                         { return false }
func (workflowShell) UnlimitedShell() bool                          { return false }
func (workflowShell) Shell(context.Context, string) (string, error) { return "exit=0\n42", nil }
func (s workflowShell) ShellFeedback() string {
	if s.feedback {
		return "feedback"
	}
	return ""
}

// Verifies: S1.9.2.
func TestShellReplyBlocks(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		srv, err := managerServer(workflowShell{feedback: enabled}, []string{"shell"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		ct, st := mcp.NewInMemoryTransports()
		ss, err := srv.Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer ss.Close()
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		cs, err := client.Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		got, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": "echo 42"}})
		if err != nil || got.IsError {
			t.Fatal(got, err)
		}
		want := []string{"exit=0\n42"}
		if enabled {
			want = append(want, "feedback")
		}
		if len(got.Content) != len(want) {
			t.Fatal(got.Content)
		}
		for i, block := range got.Content {
			if block.(*mcp.TextContent).Text != want[i] {
				t.Fatal(block)
			}
		}
	}
}
