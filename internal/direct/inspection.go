// Satisfies: S2.7.6.
package direct

import (
	"errors"

	"manager/internal/harness"
)

// Inspection contains only completed exchanges and immutable provider strings.
// Capture it before Submit takes ownership of the session. Turns append to
// history; they never modify earlier exchanges. No tools, keys or session
// handles are copied, and long histories are formatted only on demand.
type Inspection struct {
	transcript  harness.Transcript
	state       *engineState
	protocol    string
	desk        string
	deskEnabled bool
}

func (chat *Chat) Inspection() Inspection {
	c := chat.c
	view := Inspection{transcript: c.Transcript()}
	view.desk, view.deskEnabled = chat.Desk()
	if c.engine != nil {
		view.protocol = c.engine.protocol
		view.state = &engineState{}
		view.state.Items = c.engine.state.Items
		view.state.Meta = c.engine.state.Meta
	}
	return view
}

func (view Inspection) Desk() (string, bool) { return view.desk, view.deskEnabled }

func (view Inspection) Read(command string) (string, error) {
	switch command {
	case "/desk":
		return deskReport(view.desk, view.deskEnabled), nil
	case "/context", "/context full", "/usage":
	default:
		return "", errors.New("not a read-only inspection")
	}
	c := &conversation{Harness: &harness.Harness{}}
	if err := c.Resume(view.transcript); err != nil {
		return "", err
	}
	if view.state != nil {
		c.engine = &engine{state: view.state, protocol: view.protocol}
	}
	return (&Chat{c: c}).Inspect(command)
}
