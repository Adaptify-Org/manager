package direct

import (
	"fmt"
	"strings"
	"syscall"
	"time"

	gohand "github.com/SARTHAK2511/GoHand"
)

const waitDelayMarker = "\n[output truncated]"

// A synchronous shell invocation owns this record. Keep shell output and the
// original Manager exchange separate from the model-facing explanation.
type shellObservationKey struct{}
type shellObservation struct {
	signal         syscall.Signal
	wait           time.Duration
	marker         int
	hostLimit      int // set when the unrequested default applied
	requestExpired bool
	hostExpired    bool
}

func (o shellObservation) render(raw string, cmd gohand.Invocation) string {
	var detail string
	switch {
	case o.requestExpired && cmd.Timeout > 0:
		detail = fmt.Sprintf("requested timeout_s=%d elapsed", cmd.Timeout/time.Second)
	case o.requestExpired && o.hostLimit > 0:
		detail = fmt.Sprintf("default %ds limit elapsed; timeout_s allows up to %d", unrequestedShellSeconds, o.hostLimit)
	case o.hostExpired && cmd.IgnoredTimeout != "":
		detail = cmd.IgnoredTimeout
	case o.signal != 0:
		detail = fmt.Sprintf("shell terminated by signal %d (%s)", o.signal, o.signal)
	case o.wait > 0:
		// Replace only our own marker. A command may print identical text
		// and transcript processing may have appended another warning.
		if o.marker <= len(raw) && strings.HasPrefix(raw[o.marker:], waitDelayMarker) {
			raw = raw[:o.marker] + raw[o.marker+len(waitDelayMarker):]
		}
		detail = fmt.Sprintf("shell exited; I/O still open after %s. Holder unknown; output may be incomplete", o.wait)
	default:
		return raw
	}
	return raw + "\n[Manager: " + detail + "]"
}
