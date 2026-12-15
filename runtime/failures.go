package runtime

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"syscall"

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

// EnginePath names the private file that keeps what an engine said about a
// failed run, beside the Process's lease and stop files in its home.
func EnginePath(home, id string) string {
	if !ValidProcessID(id) {
		return ""
	}
	return filepath.Join(home, id+".engine")
}

// keepEngineWords writes what the engine said about a failed run to the
// operator's own file, mode 0600. The words may quote a provider's reply or
// name the account, so no result, event, history or record holds them;
// manager trace names the file.
func (h *Host) keepEngineWords(id string, words []byte) {
	path := EnginePath(h.home, id)
	if len(words) == 0 || path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(words)
}
