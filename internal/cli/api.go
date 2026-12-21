package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/runtime"
)

// The trusted application launches this server with a fixed registry and
// Actor. Agent-facing MCP servers never register these control tools.
// Satisfies: S1.7.1.
type processAPI struct {
	host     *runtime.Host
	inbox    *runtime.Inbox
	dir      string
	actor    string
	revision uint64
}

// The SDK describes and checks the envelope. Pass the original bytes to
// RunTask so version, size, workspace identity and schema checks stay shared.
type runInput struct {
	Model          string            `json:"model,omitempty"`
	Account        string            `json:"account,omitempty"`
	AllowSplit     bool              `json:"allow_split,omitempty"`
	CaptureChanges bool              `json:"capture_changes,omitempty"`
	VerifyChanges  bool              `json:"verify_changes,omitempty"`
	Checks         string            `json:"checks,omitempty"`
	Previous       string            `json:"previous_change,omitempty"`
	Review         map[string]string `json:"review,omitempty"`
	Version        int               `json:"version"`
	RequestID      string            `json:"request_id"`
	Project        string            `json:"project,omitempty"`
	WorkspaceID    string            `json:"workspace_id,omitempty"`
	Scope          string            `json:"scope,omitempty"`
	Input          map[string]any    `json:"input"`
}

type inspectInput struct {
	RequestID string `json:"request_id"`
}

type stopInput struct {
	RequestID string `json:"request_id"`
	ProcessID string `json:"process_id"`
}

func (o options) api() error {
	if len(o.args) != 1 || o.json {
		return errors.New("use manager api ACTOR with an MCP client on stdio")
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	r, err := runtime.Read(p.Dir)
	if err != nil || !r.Actors[o.args[0]].Agent.ModelTask() {
		return errors.New("api requires a registered model Actor")
	}
	h, err := open(p)
	if err != nil {
		return err
	}
	a := processAPI{host: h, dir: p.Dir, actor: o.args[0], revision: r.Revision}
	a.inbox = h.OpenInbox(&r, a.actor)
	server := mcp.NewServer(&mcp.Implementation{Name: "manager-api", Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "run", Description: "Submit one version 1 Manager task. A progress token enables lifecycle events."}, a.run)
	mcp.AddTool(server, &mcp.Tool{Name: "inspect", Description: "Read this Actor's Process status and metadata for a request."}, a.inspect)
	mcp.AddTool(server, &mcp.Tool{Name: "stop", Description: "Stop one live task matching both IDs."}, a.stop)
	if a.inbox != nil {
		addInbox(server, a.inbox)
	}
	if a.inbox.SupportsBoard() {
		addBoard(server, a.inbox)
	}
	ctx, cancel := interrupt()
	defer cancel()
	return server.Run(ctx, &mcp.StdioTransport{})
}

func (a processAPI) find(request string) (*runtime.Process, error) {
	r, err := runtime.Read(a.dir)
	if err != nil {
		return nil, errors.New("registry_unavailable")
	}
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := &r.Processes[i]
		if request != "" && p.RequestID == request && p.Actor == a.actor && p.Revision == a.revision {
			return p, nil
		}
	}
	return nil, errors.New("unknown_request")
}

func (a processAPI) inspect(_ context.Context, _ *mcp.CallToolRequest, in inspectInput) (*mcp.CallToolResult, any, error) {
	p, err := a.find(in.RequestID)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{
		"actor": a.actor, "request_id": p.RequestID, "process_id": p.ID, "instance_id": p.InstanceID,
		"status": p.Status, "account": p.Account, "model": p.ResolvedModel(), "stoppable": p.Stoppable, "events": eventCursor{}.next(p, false),
	}, nil
}

func (a processAPI) stop(ctx context.Context, _ *mcp.CallToolRequest, in stopInput) (*mcp.CallToolResult, any, error) {
	if in.RequestID == "" || in.ProcessID == "" {
		return nil, nil, errors.New("invalid_request")
	}
	p, err := a.find(in.RequestID)
	if err != nil || p.ID != in.ProcessID {
		return nil, nil, errors.New("unknown_request")
	}
	status, err := a.host.StopID(ctx, a.actor, in.ProcessID, in.RequestID)
	if err != nil {
		return nil, nil, err
	}
	return nil, runtime.TaskResponse{RequestID: in.RequestID, ProcessID: in.ProcessID, InstanceID: p.InstanceID, Status: status}, nil
}

func (a processAPI) run(ctx context.Context, req *mcp.CallToolRequest, in runInput) (*mcp.CallToolResult, any, error) {
	src := bytes.NewReader(req.Params.Arguments)
	submit := func(started func(string)) runtime.TaskResponse {
		return a.host.RunAPITask(ctx, a.actor, src, a.revision, a.inbox, started)
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return nil, submit(nil), nil
	}

	// Watch only the Process admitted by this call. A duplicate request
	// can return the original ID, but must never subscribe to its events.
	started := make(chan string, 1)
	done := make(chan runtime.TaskResponse, 1)
	go func() {
		done <- submit(func(id string) { started <- id })
	}()
	id := ""
	seen := eventCursor{}
	var sequence float64
	observe := func() {
		p, err := a.find(in.RequestID)
		if err != nil || p.ID != id {
			return
		}
		for _, e := range seen.next(p, false) {
			data, _ := json.Marshal(e)
			sequence++
			_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
				ProgressToken: token, Progress: sequence, Message: string(data),
			})
		}
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case id = <-started:
			observe()
		case <-tick.C:
			if id != "" {
				observe()
			}
		case result := <-done:
			// A short task can finish before the first notification.
			select {
			case id = <-started:
			default:
			}
			if id != "" {
				observe()
			}
			return nil, result, nil
		}
	}
}
