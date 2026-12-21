// Satisfies: S2.7.6. Live activity is UI-local, never a provider request.
package cli

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Retain public updates, descriptions and completion metadata only, not commands,
// arguments, outputs, streamed text or the contents of follow-up messages.
type agentStep struct {
	number                               int
	name, description, progress, outcome string
	started                              time.Time
	elapsed                              time.Duration
	warning                              bool
}

type partnerActivity struct {
	budget                     budgetView
	prior                      direct.Inspection
	calls, delivered, requests int
	active                     *agentStep
	recent                     []agentStep
	elapsed                    time.Duration
	phaseAt                    time.Time
}

func (a *partnerActivity) record(now time.Time, call *harness.Call) {
	a.finish(now, direct.Update{})
	a.calls++
	// Snapshot the public note at tool start, never the result or a later
	// clarification answer. Long notes remain available in full in Chat.
	description := strings.Join(strings.Fields(call.Description), " ")
	progress := runewidth.Truncate(strings.Join(strings.Fields(call.Progress), " "), 320, "…")
	if progress == description {
		progress = ""
	}
	a.active = &agentStep{number: a.calls, started: now, name: call.Name, description: description, progress: progress}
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

// Only describe events we have observed, never infer provider-side work.
func (ch *centerChat) phaseLine(now time.Time, width int) string {
	d := ch.direct
	a := &d.activity
	since := a.phaseAt
	if since.IsZero() {
		since = ch.started
	}
	state := ch.run.status
	if d.stopping {
		state = "Cancelling"
	} else if d.clarify != nil {
		state = "Answer needed · /answer"
	} else if d.signIn != nil {
		state = "Sign-in paused · /login"
	} else if s := a.active; s != nil {
		since = s.started
		state = "Running · " + s.description
		if s.description == "" {
			state = "Running · " + s.name
		}
	} else if state == "Awaiting reply" || state == "Waiting for model" {
		state = "Awaiting first response"
		if a.calls > 0 {
			state = fmt.Sprintf("Awaiting reply · T%d", a.calls)
		} else if a.delivered > 0 {
			state = "Awaiting follow-up reply"
		} else if a.requests > 1 {
			state = "Awaiting next response"
		}
	}
	prefix := stepTime(now.Sub(since)) + " · "
	if a.requests > 0 && a.active == nil {
		prefix += fmt.Sprintf("Req %d · ", a.requests)
	}
	if runewidth.StringWidth(prefix+state) > width && state == "Awaiting first response" {
		state = "Awaiting reply"
	}
	line := prefix + strings.Join(strings.Fields(state), " ")
	if model := ch.key.actor; model != "" && runewidth.StringWidth(line+" · "+model) <= width {
		line += " · " + model
	}
	return runewidth.Truncate(line, width, "…")
}

func (d *harnessView) contextLine(width int) string {
	m := d.meter
	if d.session.Connection == "Claude" {
		if m.Input > 0 {
			return fmt.Sprintf("Turn input · %d tokens", m.Input)
		}
		if b := d.activity.budget.sample; b != nil {
			return fmt.Sprintf("Manager replay ~%d tokens", b.Total())
		}
		return "Turn input · not reported yet"
	}
	limit := "?"
	if m.Window > 0 {
		limit = fmt.Sprint(m.Window)
		if m.EstimatedWindow {
			limit = "~" + limit
		}
	}
	if m.Input <= 0 {
		if m.Window > 0 {
			return "Context · window " + limit
		}
		return "Context · not reported yet"
	}
	line := fmt.Sprintf("Context %d / %s", m.Input, limit)
	if m.Window > 0 {
		pct := fmt.Sprintf(" · %.0f%%", 100*float64(m.Input)/float64(m.Window))
		if len(line)+len(pct)-1 <= width {
			line += pct
		}
	}
	return line
}

// Keep the full note scrollable in Details without crowding the timeline
// in Summary. The desk is untrusted text, not markup or terminal controls.
func agentDeskRows(note string, width int, details bool) []string {
	text := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r != '\n' && !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, strings.ReplaceAll(note, "\r\n", "\n")))
	if text == "" {
		return nil
	}
	if details {
		return wrapCenter(text, width)
	}
	rows := wrapCenter(runewidth.Truncate(text, width*3+1, "…"), width)
	if len(rows) > 3 {
		rows = rows[:3]
		rows[2] = runewidth.Truncate(rows[2], width-1, "") + "…"
	}
	return rows
}

// The current action stays above the scroll region, even on a short split.
func (c *center) drawAgent(screen tcell.Screen, v *signatureView, put func(int, tcell.Style, string), accent, warning tcell.Style, x, width, h int) {
	ch := c.chat
	d := ch.direct
	a := &d.activity
	details := d.agentDetails
	normal := tcell.StyleDefault
	bold, muted := normal.Bold(true), normal.Dim(true)
	now := time.Now()
	state, style := "Idle", bold
	showAction := false
	elapsed := a.elapsed
	turn := "Last turn"
	switch {
	case ch.run != nil:
		turn, elapsed = "This turn", now.Sub(ch.started)
		since := a.phaseAt
		if since.IsZero() {
			since = ch.started
		}
		state = ch.phaseLine(now, width)
		switch {
		case d.stopping:
			state, style = "Cancelling", warning
		case d.clarify != nil:
			state, style = "Answer needed · /answer", warning
		case d.signIn != nil:
			state, style = "Sign-in paused · /login", warning
		case a.active != nil:
			state, since = "Working", a.active.started
			if details {
				state = fmt.Sprintf("Running tool #%d", a.calls)
			} else {
				showAction = a.active.description != ""
			}
		}
		if details && a.active != nil {
			state += " · " + stepTime(now.Sub(since))
		}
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
	headline, toggle := "Summary", "d Details"
	if details {
		headline, toggle = "Details", "d Summary"
	}
	if elapsed > 0 {
		headline += " · " + stepTime(elapsed)
	}
	line(screen, x, 2, width-len(toggle)-1, muted, headline)
	pos := x + width - len(toggle)
	line(screen, pos, 2, len(toggle), normal.Underline(true), toggle)
	c.control(pos, 2, toggle, "agentDetails")
	// Keep the action pinned. The progress note is what the agent told
	// the user, not a conclusion inferred from a process exit code.
	y := 3
	pinned := func(st tcell.Style, text string, limit int) {
		if limit <= 0 {
			return
		}
		rows := wrapCenter(runewidth.Truncate(text, width*limit, "…"), width)
		for i, row := range rows {
			if i >= limit {
				break
			}
			if i == limit-1 && len(rows) > limit {
				row = runewidth.Truncate(row, width-1, "") + "…"
			}
			put(y, st, row)
			y++
		}
	}
	active := a.active
	if showAction {
		pinned(bold, "Now · "+active.description, min(3, h-8))
	} else {
		put(y, style, state)
		y++
		if active != nil && (details || active.description != "") {
			text := active.description
			if details {
				text = active.name
				if active.description != "" {
					text += " · " + active.description
				}
			}
			pinned(normal, text, min(2, h-5-y))
		}
	}
	if active != nil && active.progress != "" {
		pinned(normal, active.progress, min(4, h-5-y))
	}
	if y < h-3 {
		put(y, normal, d.contextLine(width))
		y++
	}
	if d.cache.warning() && y < h-4 {
		put(y, warning, d.cache.badge(width))
		y++
	}
	if details && y < h-3 && (ch.run != nil || elapsed > 0) {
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
	if n := d.session.Pending() + len(d.batch.parts) + len(d.commands); n > 0 && y < h-3 {
		put(y, bold, fmt.Sprintf("Queue · %d staged · %d waiting", len(d.batch.parts), n-len(d.batch.parts)))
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
	// During a turn only read the immutable pre-turn snapshot.
	desk := d.session.Desk
	if ch.run != nil {
		desk = a.prior.Desk
	}
	if note, ok := desk(); ok {
		if rows := agentDeskRows(note, width, details); len(rows) > 0 {
			title := "Desk"
			if ch.run != nil {
				title += " · before turn"
			}
			add(accent, title)
			for _, row := range rows {
				lines = append(lines, chatLine{text: row, style: normal})
			}
		}
	}
	if details {
		if note, ok := desk(); !ok {
			add(muted, "Desk · unavailable")
		} else if strings.TrimSpace(note) == "" {
			add(muted, "Desk · empty")
		}
		add(accent, "Context · /context budget")
		if m := d.meter; m.Input > 0 && m.CacheKnown && m.Cached >= 0 && m.Cached <= m.Input {
			add(normal, fmt.Sprintf("Cached %d · fresh %d", m.Cached, m.Input-m.Cached))
		}
		for _, l := range a.budget.detailLines() {
			add(normal, l)
		}
	}
	timelineStart := len(lines)
	stepRows := make([]int, len(a.recent))
	shown := false
	for i := len(a.recent) - 1; i >= 0; i-- {
		s := a.recent[i]
		// Don't fill the summary with anonymous successful shell calls.
		if !details && !s.warning && s.description == "" && s.progress == "" {
			continue
		}
		if !shown {
			add(accent, "Recent activity")
		}
		shown = true
		start := len(lines)
		if details {
			mark, st := "✓ ", bold
			if s.warning {
				mark, st = "! ", warning
			}
			add(st, mark+fmt.Sprintf("#%d %s · %s · %s", s.number, s.name, s.outcome, stepTime(s.elapsed)))
			if s.description != "" {
				add(normal, s.description)
			}
		} else {
			text := s.description
			if text == "" {
				text, s.progress = s.progress, ""
			}
			if text == "" {
				text = s.name
			}
			if s.warning {
				add(warning, "! "+text+" · "+s.outcome)
			} else {
				add(normal, "• "+text)
			}
		}
		if s.progress != "" {
			add(muted, s.progress)
		}
		stepRows[i] = len(lines) - start
	}
	// Anchor the row being read, including when a full timeline evicts
	// its oldest step. Only the top position follows new completions.
	if v.scroll > 0 && v.scroll >= timelineStart && v.timelineLast != 0 && len(a.recent) > 0 {
		for i := len(a.recent) - 1; i >= 0 && a.recent[i].number > v.timelineLast; i-- {
			v.scroll += stepRows[i]
		}
	}
	v.timelineLast = 0
	if len(a.recent) > 0 {
		v.timelineLast = a.recent[len(a.recent)-1].number
	}
	if details {
		add(accent, "Session details")
		add(normal, strings.TrimSpace(ch.inspectPartner()))
	}
	c.pageSize = max(1, h-2-y)
	v.scroll = min(v.scroll, max(0, len(lines)-c.pageSize))
	for i, l := range lines[v.scroll:min(len(lines), v.scroll+c.pageSize)] {
		put(y+i, l.style, l.text)
	}
	if v.scroll > 0 {
		c.controlsRow(put, x, h-2, width, "↑ Latest", "agentLatest")
	} else if !d.panelOpen {
		c.controlsRow(put, x, h-2, width, "← Chat", "chat", "Board", "focusBoard", "↑", "Up", "↓", "Down")
	} else if ch.inspect == v {
		c.controlsRow(put, x, h-2, width, "Esc chat", "Esc", "↑", "Up", "↓", "Down")
	}
}
