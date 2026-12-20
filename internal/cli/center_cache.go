package cli

import (
	"fmt"

	"manager/internal/direct"
)

// UI only. Never count a saved meter as a new request, or turn a missing
// counter into a miss. Large cold requests can be normal after a prefix edit.
const largeCacheInput = 20_000
const lowCacheRun = 3

type cacheWatch struct {
	input, cached int64
	low           int
}

func (w *cacheWatch) record(input, cached int64, known bool) {
	if !known || input <= 0 || input > 1<<40 || cached < 0 || cached > input {
		*w = cacheWatch{}
		return
	}
	w.input, w.cached = input, cached
	if input >= largeCacheInput && 2*cached < input {
		w.low++
	} else {
		w.low = 0
	}
}

func (w cacheWatch) warning() bool { return w.low >= lowCacheRun }

// Claude's final meter is the aggregate for the whole turn. Only individual
// main assistant messages are comparable to a request on the other routes.
func (d *harnessView) observeCache(u direct.Update) {
	if d.session == nil || d.activity.budget.summarizing {
		return
	}
	if d.session.Connection == "Claude" {
		if h := u.Replay; h != nil {
			d.cache.record(h.Input, h.Cached, h.Input > 0)
		}
	} else if m := u.Usage; m != nil {
		d.cache.record(m.Input, m.Cached, m.CacheKnown)
	}
}

func (d *harnessView) resetCache() {
	d.cache = cacheWatch{}
	if d.session.Connection != "Claude" {
		d.cache.record(d.meter.Input, d.meter.Cached, d.meter.CacheKnown)
		d.cache.low = 0
	}
}

func (w cacheWatch) badge(width int) string {
	if w.input == 0 {
		return ""
	}
	pct := fmt.Sprintf("%d%%", 100*w.cached/w.input)
	label, short := "Last cached "+pct, "Cache "+pct
	if w.warning() {
		label, short = "Low cache "+pct+" - /context budget", "! Cache "+pct
	}
	if len(label) <= width {
		return label
	}
	if len(short) <= width {
		return short
	}
	return ""
}

func (w cacheWatch) report() string {
	if w.input == 0 {
		return ""
	}
	s := fmt.Sprintf("Last request with cache data: %d%% cached (%d of %d input tokens)\n", 100*w.cached/w.input, w.cached, w.input)
	if w.warning() {
		s += fmt.Sprintf("Low cache reuse: %d consecutive requests of at least %d tokens each reused less than half their input. A changed prefix or expired cache can cause this. This is not a quota percentage.\n", w.low, largeCacheInput)
	}
	return s
}
