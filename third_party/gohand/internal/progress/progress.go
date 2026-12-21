// Package progress ports freehand/runtime/progress.py: opt-in progress reminders that ride existing requests.
package progress

import (
	"time"

	"github.com/SARTHAK2511/GoHand/internal/textutil"
)

const Prompt = `
## Progress updates
Before your first tool call, state in one sentence what you are about to do. While working, give short updates at
key moments: when you find something, change direction, or hit a blocker. Brief is good; silent is not. One sentence
per update is almost always enough. Use the person's language.
Share useful findings, decisions and next steps, not your internal deliberation. Group related operations into one
update rather than narrating each tool call. Do not invent progress or repeat an update when nothing has changed.
Before a lengthy operation, briefly say what you are doing and why. If work remains, include your update with the
next tool call in the same response: a reply without a tool call ends your turn. Finish with the result, not a promise
to keep working.
`

const ReminderText = "[harness] The user hasn't heard from you in a while. As you continue, keep them updated when there's " +
	"something to tell: a finding, a change of plan, or a blocker. One short sentence is enough; don't " +
	"narrate internal deliberation or invent progress. If work remains, include the update with your next " +
	"tool call in the same response."

const (
	SilentResponses = 5
	SilentSeconds   = 60
	MaxReminders    = 3
)

var start = time.Now()

// Monotonic is time.monotonic() in seconds.
func Monotonic() float64 { return time.Since(start).Seconds() }

// Reminder is one user turn's silence budget.
type Reminder struct {
	Clock  func() float64
	Since  float64
	Silent int
	Sent   int
}

// NewReminder takes a clock (nil: monotonic seconds).
func NewReminder(clock func() float64) *Reminder {
	if clock == nil {
		clock = Monotonic
	}
	return &Reminder{Clock: clock, Since: clock()}
}

// Observe records the text of one model response.
func (r *Reminder) Observe(text string) {
	if textutil.Strip(text) != "" {
		r.Since = r.Clock()
		r.Silent, r.Sent = 0, 0
	} else {
		r.Silent++
	}
}

// Note returns the reminder text and true when one is due.
func (r *Reminder) Note() (string, bool) {
	if r.Silent == 0 || r.Sent >= MaxReminders {
		return "", false
	}
	if r.Silent < SilentResponses && r.Clock()-r.Since < SilentSeconds {
		return "", false
	}
	r.Sent++
	r.Silent = 0
	r.Since = r.Clock()
	return ReminderText, true
}
