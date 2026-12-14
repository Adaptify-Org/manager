package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/internal/inbox"
	"manager/runtime"
)

// The SDK validates a map. Check the original object too, before a
// duplicate project, workspace or message ID can select a different item.
func inboxTool[T any](server *mcp.Server, tool *mcp.Tool, handle mcp.ToolHandlerFor[T, any]) {
	mcp.AddTool(server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in T) (*mcp.CallToolResult, any, error) {
		dec := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
		seen := map[string]bool{}
		if _, err := dec.Token(); err == nil {
			for dec.More() {
				key, err := dec.Token()
				name, ok := key.(string)
				if err != nil || !ok || seen[name] || dec.Decode(new(json.RawMessage)) != nil {
					return nil, nil, errors.New("invalid_request")
				}
				seen[name] = true
			}
		}
		return handle(ctx, req, in)
	})
}

// Only the trusted application gets these four operations. The Actor
// cannot address another workspace, publish, acknowledge or start a run.
// Satisfies: S1.7.2.
func addInbox(server *mcp.Server, box *runtime.Inbox) {
	type notifyInput struct {
		runtime.InboxAddress
		inbox.Message
	}
	type ackInput struct {
		runtime.InboxAddress
		ID string `json:"id"`
	}
	type watchInput struct {
		runtime.InboxAddress
		Watch       *inbox.Watch `json:"watch,omitempty"`
		WaitSeconds int          `json:"wait_seconds,omitempty"`
	}
	inboxTool(server, &mcp.Tool{Name: "notify", Description: "Queue an update by unique ID. Mode later waits for a watch or manual check. Mode now is immediately ready. Never starts a turn."},
		func(_ context.Context, _ *mcp.CallToolRequest, in notifyInput) (*mcp.CallToolResult, any, error) {
			var status inbox.Status
			var duplicate bool
			err := box.Update(in.InboxAddress, func(q *inbox.Queue) error {
				now := time.Now()
				var err error
				duplicate, err = q.Notify(in.Message, now)
				status, _ = q.Inspect(now, false)
				return err
			})
			return nil, map[string]any{"duplicate": duplicate, "status": status}, err
		})
	inboxTool(server, &mcp.Tool{Name: "inbox", Description: "Read pending messages and readiness without consuming them."},
		func(_ context.Context, _ *mcp.CallToolRequest, in runtime.InboxAddress) (*mcp.CallToolResult, any, error) {
			var status inbox.Status
			var messages []inbox.Message
			err := box.Update(in, func(q *inbox.Queue) error {
				status, messages = q.Inspect(time.Now(), true)
				return nil
			})
			return nil, map[string]any{"status": status, "messages": messages}, err
		})
	inboxTool(server, &mcp.Tool{Name: "ack", Description: "Acknowledge one pending version by exact message ID."},
		func(_ context.Context, _ *mcp.CallToolRequest, in ackInput) (*mcp.CallToolResult, any, error) {
			err := box.Update(in.InboxAddress, func(q *inbox.Queue) error { return q.Ack(in.ID) })
			return nil, map[string]bool{"acknowledged": err == nil}, err
		})
	inboxTool(server, &mcp.Tool{Name: "watch", Description: "Set a watch or wait up to 60 seconds for ready messages without starting a turn. Omit watch to preserve it. An empty watch resets to manual."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in watchInput) (*mcp.CallToolResult, any, error) {
			if in.WaitSeconds < 0 || in.WaitSeconds > 60 {
				return nil, nil, errors.New("invalid_wait")
			}
			status, err := box.Watch(ctx, in.InboxAddress, in.Watch, time.Duration(in.WaitSeconds)*time.Second)
			return nil, status, err
		})
}
