// Satisfies: S2.7.6.
package cli

import (
	"fmt"
	"strings"
	"time"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Kept by the terminal event loop, not the model worker. Include only public
// descriptions: command bodies, outputs and raw responses stay out of here.
type partnerActivity struct {
	prior   direct.Inspection
	calls   int
	recent  []string
	elapsed time.Duration
}

func (a *partnerActivity) record(call *harness.Call) {
	a.calls++
	label := call.Name
	if desc := strings.Join(strings.Fields(call.Description), " "); desc != "" {
		label += " · " + desc
	}
	if len(a.recent) == 8 {
		a.recent = a.recent[1:]
	}
	a.recent = append(a.recent, label)
}

func (ch *centerChat) inspectPartner() string {
	d := ch.direct
	a := &d.activity
	var b strings.Builder
	state := "Idle"
	elapsed := a.elapsed
	switch {
	case ch.run != nil:
		elapsed = time.Since(ch.started)
		state = ch.run.status
		if d.stopping {
			state = "Cancelling"
		}
	case ch.failure != "":
		state = "Turn stopped · see chat"
	case len(d.batch.parts) > 0:
		state = "Grouping your message"
	}
	fmt.Fprintf(&b, "Status    %s\n", state)
	if ch.run != nil || elapsed > 0 {
		label := "This turn"
		if ch.run == nil {
			label = "Last turn"
		}
		fmt.Fprintf(&b, "%s  %s · %d tool calls\n", label, elapsed.Truncate(time.Second), a.calls)
	}
	fmt.Fprintf(&b, "Model     %s\nRuntime   %s\nAccess    %s\n", d.session.Model, d.session.Runtime, d.session.Mode)
	if d.team != nil {
		fmt.Fprintf(&b, "Team      %s · read-only status\n", d.team.Display())
	}
	fmt.Fprintf(&b, "Session   %s · %d completed turns\n", d.session.ID, len(ch.turns))
	if d.build.path != "" {
		fmt.Fprintf(&b, "Build     %s\n", d.build.id())
	}
	if n := d.session.Pending(); n != 0 || len(d.batch.parts) != 0 {
		fmt.Fprintf(&b, "Queue     %d grouping · %d awaiting pickup\n", len(d.batch.parts), n)
	}
	fmt.Fprintf(&b, "\n%s\n", d.meter.String())
	if len(a.recent) > 0 {
		b.WriteString("\nRecent tools · newest first\n")
		for i := len(a.recent) - 1; i >= 0; i-- {
			fmt.Fprintf(&b, "%d. %s\n", a.calls-len(a.recent)+i+1, a.recent[i])
		}
	}
	return b.String()
}

func (ch *centerChat) toggleInspector() {
	if ch.inspect != nil {
		if ch.inspect.live {
			ch.editing = ch.editing || ch.inspect.wasEditing
			ch.inspect = nil
			ch.direct.dock = nil
		}
		return
	}
	if ch.direct.dock != nil && ch.direct.panelOpen {
		ch.direct.dock = nil
		return
	}
	ch.openInspector()
}

func (ch *centerChat) openInspector() {
	ch.direct.undo = false
	ch.inspect = &signatureView{page: "context", live: true, wasEditing: ch.editing}
	ch.editing = false
}

func (ch *centerChat) pendingTurn() bool {
	return ch.run != nil || len(ch.direct.batch.parts) > 0
}

func duringTurn(name string) bool {
	switch name {
	case "inspect", "context", "context full", "usage", "help":
		return true
	}
	return false
}
