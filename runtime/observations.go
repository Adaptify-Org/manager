package runtime

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"manager/internal/driver"
	"manager/internal/services"
)

// toolFailures bounds the failed calls a running Process keeps by key. A
// run fails at the first call its engine reports failed, so its word is
// among the first the server records: that call's and those of the calls
// sent with it. 128 keys, two per call, are more than a model sends at
// once, and keep the record's map within about 12 KiB.
const toolFailures = 128

// An MCP subprocess can outlive a slot. Only its original Process can
// receive its observations. Telemetry failures must not retry a tool.
// Satisfies: F2.16, F2.17.
func (m messenger) observe(o services.Observation) {
	_ = m.host.locked(func(r *Registry) error {
		p := r.live(m.name, m.id)
		if p != nil && p.Status == "running" && o.Copy != nil {
			p.Copy = o.Copy
			return m.host.save(r)
		}
		if p == nil || p.Status != "running" || p.Usage == nil {
			return nil
		}
		u := p.Usage
		if u.MCP == nil {
			u.MCP = &driver.MCPUsage{}
		}
		switch {
		case o.Failure != "":
			if p.ToolFailures == nil {
				p.ToolFailures = make(map[string]string)
			}
			for _, key := range driver.CallKeys(o.Tool, o.Call, o.Arguments) {
				if len(p.ToolFailures) < toolFailures {
					p.ToolFailures[key] = o.Failure
				}
			}
		case o.Tool != "":
			if u.Tools == nil {
				u.Tools = make(map[string]int)
			}
			u.Tools[o.Tool]++
		case o.Instructions != nil:
			u.MCP.InstructionsBytes = o.Instructions
		case o.Definitions != nil:
			u.MCP.DefinitionsBytes = o.Definitions
		case o.Result != nil:
			u.MCP.ResultBytes += *o.Result
			u.MCP.Results++
		case o.Workspace != nil:
			u.MCP.WorkspaceBytes = o.Workspace
		}
		return m.host.save(r)
	})
}

// meter keeps the provider's running counts and the task's deadline on a
// running Process. One writer holds only the latest values, so the task
// never waits on the registry. A failed write is dropped: the next reading
// or the final record carries it.
// Satisfies: F2.17, F1.22.
type meter struct {
	mu       sync.Mutex
	usage    *driver.Usage
	deadline *time.Time
	ready    chan struct{}
}

func (m *meter) Usage(u driver.Usage)  { m.set(func() { m.usage = &u }) }
func (m *meter) Deadline(at time.Time) { m.set(func() { m.deadline = &at }) }

func (m *meter) set(change func()) {
	m.mu.Lock()
	change()
	m.mu.Unlock()
	select {
	case m.ready <- struct{}{}:
	default:
	}
}

func (h *Host) meter(name, id string) (*meter, func()) {
	m := &meter{ready: make(chan struct{}, 1)}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-m.ready:
			}
			m.mu.Lock()
			u, at := m.usage, m.deadline
			m.mu.Unlock()
			_ = h.locked(func(r *Registry) error {
				p := r.live(name, id)
				if p == nil || p.Status != "running" {
					return nil
				}
				changed := u != nil && advance(p.Usage, *u)
				if at != nil && (p.Deadline == nil || !p.Deadline.Equal(*at)) {
					p.Deadline, changed = at, true
				}
				if !changed {
					return nil
				}
				return h.save(r)
			})
		}
	}()
	return m, func() { close(done); <-stopped }
}

// gauge shows a model task its own record. Saves are atomic renames, so a
// plain read never waits for the registry lock. A failed read leaves the
// tool result without a meter.
func (m messenger) gauge() string {
	r, err := m.host.read()
	if err != nil {
		return ""
	}
	p := r.live(m.name, m.id)
	if p == nil || p.Status != "running" || p.RequestID == "" || !p.Definition.Agent.ModelTask() {
		return ""
	}
	return p.meterLine(time.Now())
}

// Leave out every value the provider has not reported. Elapsed time is
// always known. One ASCII line stays under 160 bytes.
func (p Process) meterLine(now time.Time) string {
	var parts []string
	if u := p.Usage; u != nil {
		if u.ModelCalls == 1 {
			parts = append(parts, "1 model call")
		} else if u.ModelCalls > 1 {
			parts = append(parts, fmt.Sprintf("%d model calls", u.ModelCalls))
		}
		switch {
		case u.ContextTokens != nil && u.ContextLimit != nil:
			parts = append(parts, "context "+compact(*u.ContextTokens)+" of "+compact(*u.ContextLimit))
		case u.ContextTokens != nil:
			parts = append(parts, "context "+compact(*u.ContextTokens))
		case u.ContextLimit != nil:
			parts = append(parts, "context limit "+compact(*u.ContextLimit))
		}
		if total := u.Total(); total != nil {
			used := compact(*total) + " tokens"
			if u.Tokens.CacheRead != nil {
				used += " (" + compact(*u.Tokens.CacheRead) + " cached)"
			}
			parts = append(parts, used)
		}
		if c := u.CostUSD; c != nil {
			parts = append(parts, "est "+dollars(*c))
		}
	}
	parts = append(parts, clock(now.Sub(p.Started))+" elapsed")
	if p.Deadline != nil {
		parts = append(parts, clock(p.Deadline.Sub(now))+" left")
	}
	return "Manager meter: " + strings.Join(parts, ", ")
}

// footer is an ended Process's meter as the one compact line a themed
// text session shows after a turn: model calls, context size, tokens with
// the share read from the cache, estimated cost and the time it took, set
// apart by middle dots. Like meterLine it leaves out every value the
// provider has not reported.
// Satisfies: S1.13.1.
func (p Process) footer(now time.Time) string {
	var parts []string
	if u := p.Usage; u != nil {
		if u.ModelCalls == 1 {
			parts = append(parts, "1 call")
		} else if u.ModelCalls > 1 {
			parts = append(parts, fmt.Sprintf("%d calls", u.ModelCalls))
		}
		if u.ContextTokens != nil {
			parts = append(parts, "context "+compact(*u.ContextTokens))
		}
		if total := u.Total(); total != nil {
			used := compact(*total) + " tokens"
			// Input counts the tokens read from the cache, so the share is
			// at most all of them.
			if read := u.Tokens.CacheRead; read != nil && *total > 0 {
				used += fmt.Sprintf(", %d%% cached", (*read*100+*total/2) / *total)
			}
			parts = append(parts, used)
		}
		if c := u.CostUSD; c != nil {
			parts = append(parts, "est "+dollars(*c))
		}
	}
	parts = append(parts, clock(now.Sub(p.Started)))
	return strings.Join(parts, " · ")
}

// team is what the replies under one Process used: the Processes whose
// parent it is, at any depth, as trace walks them. Their tokens and cost
// count as Manager's daily limits count them: a final reading, or the
// measured one of a reply its sender's end cut short (ended_by_sender).
// A reply without either, or a cut one, makes the sums a lower bound.
type team struct {
	replies, tokenRuns, costRuns int
	tokens                       int64
	cost                         float64
	// short says the token sum misses a reply's tokens; costShort says
	// a reply's reading is missing, partial or still being written, so the
	// cost sum may miss part of it. A completed reply whose account
	// reports no cost only lowers costRuns.
	short, costShort bool
}

// teammates sums the replies under the Process id. A Process is counted
// once, so a parent ID that loops ends the walk.
func (r Registry) teammates(id string) team {
	children := make(map[string][]Process)
	for _, p := range r.Processes {
		if p.ParentID != "" {
			children[p.ParentID] = append(children[p.ParentID], p)
		}
	}
	var t team
	seen := map[string]bool{id: true}
	next := children[id]
	for len(next) > 0 {
		p := next[0]
		next = next[1:]
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		next = append(next, children[p.ID]...)
		t.replies++
		u := p.Usage
		partial := u == nil || u.Partial || p.active()
		t.costShort = t.costShort || partial
		if u == nil || partial && !p.cut() {
			continue
		}
		if total := u.Total(); total != nil {
			t.tokenRuns++
			t.tokens += *total
			t.short = t.short || partial
		}
		if u.CostUSD != nil {
			t.costRuns++
			t.cost += *u.CostUSD
		}
	}
	t.short = t.short || t.tokenRuns < t.replies
	return t
}

// parts words the replies' sums as the meter does: at least where a
// sum is a lower bound, and for how many replies the cost is known when
// it is not all of them, since an account such as ChatGPT reports none.
func (t team) parts() []string {
	parts := []string{fmt.Sprintf("%d replies", t.replies)}
	if t.replies == 1 {
		parts[0] = "1 reply"
	}
	switch {
	case t.tokenRuns == 0:
		parts = append(parts, "tokens unknown")
	case t.short:
		parts = append(parts, "at least "+compact(t.tokens)+" tokens")
	default:
		parts = append(parts, compact(t.tokens)+" tokens")
	}
	if t.costRuns == 0 {
		return append(parts, "cost unknown")
	}
	cost := "est " + dollars(t.cost)
	if t.costShort {
		cost = "est at least " + dollars(t.cost)
	}
	if t.costRuns < t.replies {
		cost += fmt.Sprintf(" for %d of %d", t.costRuns, t.replies)
	}
	return append(parts, cost)
}

// dollars writes a cost to the cent from a dollar up, and to a hundredth
// of a cent below, where a turn's cost usually lies.
func dollars(c float64) string {
	if c >= 1 {
		return fmt.Sprintf("$%.2f", c)
	}
	return fmt.Sprintf("$%.4f", c)
}

// compact writes 18234 as 18.2K and 200000 as 200K.
func compact(n int64) string {
	v, unit := float64(n), ""
	for _, next := range []string{"K", "M", "G"} {
		if v < 999.95 {
			break
		}
		v, unit = v/1000, next
	}
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + unit
}

// clock writes whole seconds as 45s, 2m05s or 1h02m.
func clock(d time.Duration) string {
	s := int64(max(d, 0) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh%02dm", s/3600, s/60%60)
}

// Only a later model call, or counters that just broke, replace a reading.
// Tool and MCP counts stay with the MCP server, which records them on the
// same Process. The final write replaces the whole record.
func advance(stored *driver.Usage, m driver.Usage) bool {
	if stored == nil || m.ModelCalls < stored.ModelCalls ||
		m.ModelCalls == stored.ModelCalls && (!m.InvalidCounters || stored.InvalidCounters) {
		return false
	}
	stored.ModelCalls, stored.Tokens, stored.InvalidCounters, stored.CostUSD = m.ModelCalls, m.Tokens, m.InvalidCounters, m.CostUSD
	stored.ContextTokens, stored.ContextLimit, stored.Partial = m.ContextTokens, m.ContextLimit, true
	return true
}

// The validated provider transcript and the MCP server describe the same
// calls. Retain the larger count per tool, even after a truncated stream.
func mergeObservations(final, observed *driver.Usage) {
	if final == nil || observed == nil {
		return
	}
	final.MCP = observed.MCP
	for tool, n := range observed.Tools {
		if final.Tools == nil {
			final.Tools = make(map[string]int)
		}
		final.Tools[tool] = max(n, final.Tools[tool])
	}
}

// A command can outlast the remaining task even though it has its own
// deadline. Alert once per shell session. Admission precedes the driver timer,
// so remaining time is approximate, not a guarantee.
// Satisfies: S1.9.4.
type shellFeedback struct {
	started time.Time
	limit   time.Duration
	warned  atomic.Bool
}

func (m messenger) ShellFeedback() string {
	f := m.feedback
	if f == nil || f.limit == 0 {
		return ""
	}
	commandLimit := 20 * time.Second
	if m.DevelopmentShell() || m.ReviewShell() {
		commandLimit = 90 * time.Second
	}
	left := f.limit - time.Since(f.started)
	if left >= commandLimit || f.warned.Swap(true) {
		return ""
	}
	if left < time.Second {
		return "[Manager: task deadline imminent]"
	}
	return fmt.Sprintf("[Manager: about %s left for this task]", left.Round(time.Second))
}
