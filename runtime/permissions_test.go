package runtime

import (
	"testing"
	"time"
)

// At the deadline a pending request is closed. Ending a Process closes all
// of its temporary grants. A decision after either boundary cannot reopen it.
// Verifies: F1.16, F2.18.
func TestPermissionExpiry(t *testing.T) {
	now := time.Now().UTC()
	p := Process{ID: "original", Status: "running", Permissions: []Permission{
		{State: "pending", Deadline: now},
		{State: "pending", Deadline: now.Add(time.Minute)},
		{State: "approved", Scope: "once"},
		{State: "approved", Scope: "run"},
		{State: "approved", Scope: "always"},
	}}
	p.expirePermissions(now)
	if p.Permissions[0].State != "expired" || p.Permissions[1].State != "pending" {
		t.Fatal(p.Permissions)
	}
	p.finish("exited")
	for i, q := range p.Permissions {
		if i < 4 && (q.State != "expired" || q.Closed == nil) || i == 4 && q.State != "approved" {
			t.Fatal(q)
		}
	}
}
