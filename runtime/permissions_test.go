package runtime

import (
	"testing"
	"time"
)

// A remembered approval holds one instance and one account and model. The
// finished Process keeps its account and model but not the binding.
// Verifies: S1.20.3.
func TestAccountApproval(t *testing.T) {
	first := Process{InstanceID: "one"}
	second := Process{InstanceID: "one", Account: "cli", Model: "anthropic/claude-test", AccountBinding: "login"}
	other := Process{InstanceID: "two", Account: "cli", Model: "anthropic/claude-test", AccountBinding: "login"}
	if first.bindInstance("grant") == second.bindInstance("grant") || second.bindInstance("grant") == other.bindInstance("grant") {
		t.Fatal("remembered permission crossed an account or instance boundary")
	}
	second.finish("succeeded")
	if second.AccountBinding != "" || second.Account != "cli" || second.Model != "anthropic/claude-test" {
		t.Fatal("history retained a private binding or lost the selected account and model")
	}
}

// At the deadline a pending request is closed. A request of a task without
// a deadline waits until the Process ends. Ending a Process closes all of
// its temporary grants. A decision after either boundary cannot reopen it.
// Verifies: F1.16, F2.18.
func TestPermissionExpiry(t *testing.T) {
	now := time.Now().UTC()
	p := Process{ID: "original", Status: "running", Permissions: []Permission{
		{State: "pending", Deadline: now},
		{State: "pending", Deadline: now.Add(time.Minute)},
		{State: "approved", Scope: "once"},
		{State: "approved", Scope: "run"},
		{State: "approved", Scope: "always"},
		{State: "pending"},
	}}
	p.expirePermissions(now.Add(365 * 24 * time.Hour))
	if p.Permissions[0].State != "expired" || p.Permissions[1].State != "expired" || p.Permissions[5].State != "pending" {
		t.Fatal(p.Permissions)
	}
	p.finish("exited")
	for i, q := range p.Permissions {
		if i != 4 && (q.State != "expired" || q.Closed == nil) || i == 4 && q.State != "approved" {
			t.Fatal(q)
		}
	}
}
