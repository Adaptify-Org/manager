package runtime

import (
	"cmp"
	"errors"

	"manager/internal/driver"
)

// Failure gives Manager's fixed word for an error one of its tools
// returned: unavailable when the messaging, inbox, board or permission the
// call needs is gone or has changed, and failed for any other error. The
// error's text is never read.
func (m messenger) Failure(err error) string {
	for _, gone := range []error{unavailable, noInbox, noBoard, stalePermission} {
		if errors.Is(err, gone) {
			return "unavailable"
		}
	}
	return "failed"
}

// cause is the cause of a failed run. A failed tool call gets the word
// Manager's tool server recorded for that tool in this run, or unreported
// when the server recorded none, as for a call the engine itself refused.
func (p *Process) cause(err error) *driver.Cause {
	c := driver.CauseOf(err)
	if c != nil && c.Tool != "" && c.Reason == "" {
		c.Reason = cmp.Or(p.ToolFailures[c.Tool], "unreported")
	}
	return c
}
