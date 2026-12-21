package runtime

import (
	"testing"

	"manager/agent"
	"manager/internal/driver"
	"manager/internal/shell"
)

// An Actor with a host shell takes a turn only in its operator's own
// foreground session, one task at a time. Every other way in is refused
// before anything starts, and the reason names what was refused.
// Verifies: S1.21.5.
func TestHostShellWaysIn(t *testing.T) {
	two := 2
	operator := &Session{operator: &shell.Operator{Folder: "/"}}
	for _, c := range []struct {
		reason string
		q      taskRequest
		a      agent.Actor
		from   *messenger
	}{
		{"", taskRequest{session: operator}, agent.Actor{}, nil},
		{"message", taskRequest{session: operator}, agent.Actor{}, &messenger{}},
		{"board", taskRequest{session: operator, Scope: "run"}, agent.Actor{}, nil},
		{"handoff", taskRequest{session: operator, CaptureChanges: true}, agent.Actor{}, nil},
		{"handoff", taskRequest{session: operator, Review: &review{}}, agent.Actor{}, nil},
		{"foreground", taskRequest{}, agent.Actor{}, nil},
		{"foreground", taskRequest{session: &Session{}}, agent.Actor{}, nil},
		{"instances", taskRequest{session: &Session{instances: true, operator: operator.operator}}, agent.Actor{}, nil},
		{"instances", taskRequest{session: operator}, agent.Actor{Limits: &agent.Limits{Concurrency: &two}}, nil},
	} {
		err := c.q.hostShell(c.a, c.from)
		if c.reason == "" && err != nil || c.reason != "" && (err == nil || err.Error() != "host_shell_refused" || driver.CauseOf(err).Reason != c.reason) {
			t.Fatal(c.reason, err)
		}
	}
}
