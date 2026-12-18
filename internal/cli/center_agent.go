// Satisfies: S2.7.6. Live activity is UI-local, never a provider request.
package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Retain public descriptions and completion metadata only, not commands,
// arguments, outputs, streamed text or the contents of follow-up messages.
type agentStep struct {
	number                     int
	name, description, outcome string
	started                    time.Time
	elapsed                    time.Duration
	warning                    bool
}

type partnerActivity struct {
	prior            direct.Inspection
	calls, delivered int
	active           *agentStep
	recent           []agentStep
	elapsed          time.Duration
	phaseAt          time.Time
}

func (a *partnerActivity) record(now time.Time, call *harness.Call) {
	a.finish(now, direct.Update{})
	a.calls++
	a.active = &agentStep{number: a.calls, started: now, name: call.Name, description: strings.Join(strings.Fields(call.Description), " ")}
}

func (a *partnerActivity) finish(now time.Time, u direct.Update) {
	s := a.active
	if s == nil {
		return
	}
	s.elapsed = now.Sub(s.started)
	switch {
	case !u.ToolDone:
		s.outcome, s.warning = "stopped", true
	case u.TimedOut:
		s.outcome, s.warning = "timed out", true
	case u.ShellExit != nil:
		s.outcome, s.warning = fmt.Sprintf("exit %d", *u.ShellExit), *u.ShellExit != 0
	default:
		s.outcome = "finished"
	}
	if len(a.recent) == 24 {
		a.recent = a.recent[1:]
	}
	a.recent = append(a.recent, *s)
	a.active = nil
}

func stepTime(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	return d.Truncate(time.Second).String()
}

func (ch *centerChat) filteringAgent() bool {
	return ch.inspect != nil && ch.inspect.live && ch.inspect.filter != nil
}
func (v *signatureView) startFilter() {
	v.filter = tview.NewInputField().SetFieldStyle(tcell.StyleDefault.Underline(true)).SetLabel("Find: ").SetLabelStyle(tcell.StyleDefault.Bold(true)).SetText(v.query).SetAcceptanceFunc(func(text string, _ rune) bool { return len(text) <= 256 })
	v.filter.SetBackgroundColor(tcell.ColorDefault)
	v.filter.Focus(nil)
	v.scroll = 0
}

// The current action stays above the scroll region, even on a short split.
func (c *center) drawAgent(screen tcell.Screen, v *signatureView, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	ch := c.chat
	d := ch.direct
	a := &d.activity
	normal := tcell.StyleDefault
	bold, muted := normal.Bold(true), normal.Dim(true)
	now := time.Now()
	state, style := "Idle", bold
	elapsed := a.elapsed
	turn := "Last turn"
	switch {
	case ch.run != nil:
		turn, elapsed = "This turn", now.Sub(ch.started)
		since := a.phaseAt
		if since.IsZero() {
			since = ch.started
		}
		state = ch.run.status
		switch {
		case d.stopping:
			state, style = "Cancelling", warning
		case d.clarify != nil:
			state, style = "Answer needed · /answer", warning
		case d.signIn != nil:
			state, style = "Sign-in paused · /login", warning
		case a.active != nil:
			state, since = fmt.Sprintf("Running tool #%d", a.calls), a.active.started
		}
		state += " · " + stepTime(now.Sub(since))
	case ch.failure != "":
		state, style = "Turn stopped · see chat", warning
	case len(d.batch.parts) > 0:
		state = "Grouping your message"
	case elapsed > 0:
		state = "Turn complete"
	}
	if !d.panelOpen {
		put(1, accent, "◆ Agent")
	}
	headline := "live inspection"
	if elapsed > 0 {
		headline += "  ·  " + stepTime(elapsed) + " total"
	}
	query := v.query
	if v.filter != nil {
		query = v.filter.GetText()
		v.filter.SetRect(x, 2, width, 1)
		v.filter.Draw(screen)
	} else if query != "" {
		put(2, bold, "Filter · "+query)
	} else {
		put(2, muted, headline)
	}
	query = strings.ToLower(strings.TrimSpace(query))
	put(3, style, state)
	y := 4
	if s := a.active; s != nil {
		text := s.name
		if s.description != "" {
			text += " · " + s.description
		}
		for _, row := range wrapCenter(runewidth.Truncate(text, width*2, "…"), width) {
			if y >= min(6, h-6) {
				break
			}
			put(y, normal, row)
			y++
		}
	}
	if ch.run != nil || elapsed > 0 {
		summary := fmt.Sprintf("%s · %d tools", turn, a.calls)
		if a.calls == 1 {
			summary = turn + " · 1 tool"
		}
		if a.delivered > 0 {
			summary += fmt.Sprintf(" · %d received", a.delivered)
		}
		put(y, normal, summary)
		y++
	}
	if n := d.session.Pending() + len(d.batch.parts) + len(d.commands); n > 0 {
		put(y, bold, fmt.Sprintf("Queue · %d staged · %d waiting", len(d.batch.parts), n-len(d.batch.parts)))
		y++
	}
	if m := d.meter; m.Window > 0 && m.Input > 0 && y < h-4 {
		prefix := ""
		if m.EstimatedWindow {
			prefix = "~"
		}
		put(y, normal, fmt.Sprintf("Input %d / %s%d · %.0f%%", m.Input, prefix, m.Window, 100*float64(m.Input)/float64(m.Window)))
		y++
	}
	var lines []chatLine
	add := func(style tcell.Style, text string) {
		for _, row := range wrapCenter(text, width) {
			lines = append(lines, chatLine{text: row, style: style})
		}
	}
	if p := d.signIn; p != nil && !d.stopping {
		if p.InvalidGrant {
			add(warning, fmt.Sprintf("HTTP %d · invalid_grant", p.Status))
		}
		add(normal, "Esc then /login for sign-in steps. /retry after renewal.")
	}
	stepRows := make([]int, len(a.recent))
	if len(a.recent) > 0 || query != "" {
		add(accent, "Timeline · newest first")
		matched := 0
		for i := len(a.recent) - 1; i >= 0; i-- {
			s := a.recent[i]
			start := len(lines)
			mark, st := "✓", bold
			if s.warning {
				mark, st = "!", warning
			}
			label := fmt.Sprintf("%s #%d %s · %s · %s", mark, s.number, s.name, s.outcome, stepTime(s.elapsed))
			if query != "" && !strings.Contains(strings.ToLower(label+" "+s.description), query) {
				continue
			}
			matched++
			add(st, label)
			if s.description != "" {
				add(normal, s.description)
			}
			stepRows[i] = len(lines) - start
		}
		if matched == 0 {
			add(normal, "No matching tools")
		}
		add(normal, "")
	}
	// Anchor the row being read, including when a full timeline evicts
	// its oldest step. Only the top position follows new completions.
	if v.scroll > 0 && v.timelineLast != 0 && len(a.recent) > 0 {
		for i := len(a.recent) - 1; i >= 0 && a.recent[i].number > v.timelineLast; i-- {
			v.scroll += stepRows[i]
		}
	}
	v.timelineLast = 0
	if len(a.recent) > 0 {
		v.timelineLast = a.recent[len(a.recent)-1].number
	}
	add(accent, "Session details")
	add(normal, strings.TrimSpace(ch.inspectPartner()))
	c.pageSize = max(1, h-2-y)
	v.scroll = min(v.scroll, max(0, len(lines)-c.pageSize))
	for i, l := range lines[v.scroll:min(len(lines), v.scroll+c.pageSize)] {
		put(y+i, l.style, l.text)
	}
	if v.filter != nil {
		c.controlsRow(put, x, h-2, width, "Enter apply", "Enter", "Esc cancel", "Esc")
	} else if !d.panelOpen {
		c.controlsRow(put, x, h-2, width, "i Find", "agentFilter", "← Chat", "chat", "Board", "focusBoard", "↑", "Up", "↓", "Down")
	} else if v.scroll > 0 {
		c.controlsRow(put, x, h-2, width, "↑ Latest", "agentLatest", "i Find", "agentFilter")
	} else if query != "" {
		c.controlsRow(put, x, h-2, width, "i Find", "agentFilter", "Esc clear", "Esc")
	} else if ch.inspect == v {
		c.controlsRow(put, x, h-2, width, "i Find", "agentFilter", "↑", "Up", "↓", "Down", "Esc chat", "Esc")
	} else {
		c.controlsRow(put, x, h-2, width, "Find tools", "agentFilter")
	}
}
