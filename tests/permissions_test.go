package tests

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/runtime"
)

type approval struct {
	runtime.Permission
	Preview runtime.Override `json:"preview"`
}

func pending(t *testing.T, s sandbox) approval {
	t.Helper()
	stop := time.Now().Add(6 * time.Second)
	for time.Now().Before(stop) {
		var rows []approval
		if err := json.Unmarshal([]byte(s.run("permissions", "--json")), &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.State == "pending" {
				return row
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("no pending request")
	return approval{}
}

// Drive an actual MCP connection while a separate operator is deciding.
// Verifies: F1.16, F2.18.
func TestPermissionDecisions(t *testing.T) {
	s := newSandbox(t)
	write(t, filepath.Join(s.dir, "Guest"), "version: 1\ndriver: mcp\npermissions: [mcp.call]\nmcp: {manager: [list, request]}\n")
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  guest: {identity: app, role: builder, agentfile: Guest, networks: [team]}\n", 1)
	messageSetup(s, doc)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "guest", Version: "1"}, nil)
	connect := func() *mcp.ClientSession {
		cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, "mcp", "guest"), TerminateDuration: time.Second}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	cs := connect()
	call := func(session *mcp.ClientSession, tool, actor, reason string) string {
		in := map[string]string{"actor": actor, "reason": reason, "message": "secret message"}
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: in})
		if err != nil || res.IsError || len(res.Content) != 1 {
			return "failed"
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	start := func(target string) (approval, chan string) {
		done := make(chan string, 1)
		session := cs
		go func() { done <- call(session, "request", target, "review") }()
		q := pending(t, s)
		if q.Actor != "guest" || q.Target != target || q.Tool != "manager.send" || q.Preview.Confirm == "" {
			t.Fatal(q)
		}
		select {
		case got := <-done:
			t.Fatal("delivered without approval", got)
		default:
		}
		return q, done
	}
	refuse := func(args ...string) {
		if s.command(ctx, args...).Run() == nil {
			t.Fatal("unexpected success", args)
		}
	}
	for _, test := range [][3]string{{"send", "reviewer", "review"}, {"approve", "reviewer", "review"},
		{"request", "hidden", "review"}, {"request", "reviewer", "secret reason"}} {
		if call(cs, test[0], test[1], test[2]) != "failed" {
			t.Fatal("unexpected tool or peer", test)
		}
	}
	a, done := start("reviewer")
	contains(t, s.run("ps"), a.ID, "Waiting for permission")
	contains(t, s.run("logs", "guest"), a.ID, "permission_pending")
	refuse("approve", a.ID, "--request-id", "other")
	refuse("-p", "other", "approve", a.ID)
	refuse("approve", a.ID, "--always", "--confirm", "other")
	s.run("deny", a.ID)
	contains(t, <-done, "denied")
	refuse("approve", a.ID)
	a, done = start("reviewer")
	s.run("approve", a.ID)
	contains(t, <-done, "secret message")
	refuse("approve", a.ID)
	a, done = start("reviewer")
	s.run("approve", a.ID, "--run")
	contains(t, <-done, "secret message")
	contains(t, call(cs, "request", "reviewer", "assistance"), "secret message")
	other, reply := start("builder")
	s.run("deny", other.ID)
	contains(t, <-reply, "denied")
	s.run("revoke", a.ID)
	a, done = start("reviewer")
	s.run("approve", a.ID, "--run")
	contains(t, <-done, "secret message")
	cs.Close()
	cs = connect()
	refuse("revoke", a.ID)
	a, done = start("reviewer")
	contains(t, s.run("approve", a.ID, "--always"), "manager.send:reviewer", a.Preview.Confirm)
	if !strings.Contains(s.run("permissions"), "pending") {
		t.Fatal("preview granted access")
	}
	s.run("approve", a.ID, "--always", "--confirm", a.Preview.Confirm)
	contains(t, <-done, "secret message")
	path := filepath.Join(filepath.Dir(s.run("connection", "path")), a.Preview.File)
	if b, err := os.ReadFile(path); err != nil || string(b) != a.Preview.Content {
		t.Fatal("file differs from preview")
	}
	cs.Close()
	cs = connect()
	contains(t, call(cs, "request", "reviewer", "review"), "secret message")
	write(t, path, "changed")
	other, reply = start("reviewer")
	s.run("deny", other.ID)
	contains(t, <-reply, "denied")
	write(t, path, a.Preview.Content)
	s.run("revoke", a.ID)
	other, reply = start("reviewer")
	s.run("deny", other.ID)
	contains(t, <-reply, "denied")
	contains(t, s.run("logs", "guest"), "permission_used", "permission_revoked", "permission_expired", "manager.request")
	if strings.Contains(s.run("permissions", "--all", "--json"), "secret") {
		t.Fatal("stored payload")
	}
	cs.Close()
	s.checkPrivate()
}
