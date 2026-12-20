package cli

import (
	"strings"
	"testing"
	"time"

	"manager/internal/direct"
	"manager/internal/harness"
)

func TestCacheWatch(t *testing.T) {
	for _, stop := range []harness.Tokens{{Input: 20000, Cached: 10000, CacheKnown: true}, {Input: 19999, CacheKnown: true}, {Input: 30000}, {Input: 20000, Cached: 21000, CacheKnown: true}, {Input: 20000, Cached: -1, CacheKnown: true}} {
		var w cacheWatch
		for i := 1; i <= 3; i++ {
			w.record(20000, 9999, true)
			if w.warning() != (i == 3) {
				t.Fatal(i, w)
			}
		}
		w.record(stop.Input, stop.Cached, stop.CacheKnown)
		if w.low != 0 || (!stop.CacheKnown || stop.Cached > stop.Input || stop.Cached < 0) && w.badge(80) != "" {
			t.Fatal(stop, w)
		}
	}
}

func TestCacheComposer(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	d := ch.direct
	ch.run = &centerTask{status: "Awaiting reply"}
	ch.started = time.Now()
	report := func(cached int64) {
		ch.updateHarness(harnessEvent{Update: direct.Update{Usage: &harness.Tokens{Input: 100000, Cached: cached, CacheKnown: true}}})
	}
	report(0)
	report(1000)
	ch.run.boardEvent = true
	report(0)
	ch.run.boardEvent = false
	if d.cache.warning() || d.cache.low != 2 {
		t.Fatal("board mixed with private usage")
	}
	report(2000)
	if !strings.Contains(d.budgetReport(), "3 consecutive requests") {
		t.Fatal(d.budgetReport())
	}
	for _, tc := range []struct {
		width int
		split bool
		want  string
	}{{38, false, "! Cache 2%"}, {80, true, "! Cache 2%"}, {112, false, "Low cache 2% - /context budget"}} {
		d.dock = nil
		if tc.split {
			d.dock = &signatureView{page: "context", live: true}
		}
		s.SetSize(tc.width, 26)
		a.draw()
		cells, _, _ := s.GetContents()
		var text strings.Builder
		for _, cell := range cells {
			text.WriteString(string(cell.Runes))
		}
		if !strings.Contains(text.String(), tc.want) || !strings.Contains(text.String(), "Esc  Normal") {
			t.Fatal(tc, text.String())
		}
	}
	report(98000)
	if d.cache.warning() || d.cache.badge(80) != "Last cached 98%" {
		t.Fatal(d.cache)
	}
	d.meter = harness.Tokens{Input: 20000, CacheKnown: true}
	d.resetCache()
	if d.cache.low != 0 || d.cache.badge(80) != "Last cached 0%" {
		t.Fatal("saved input counted as new request")
	}
	d.session.Connection = "Claude"
	d.resetCache()
	report(0)
	if d.cache.input != 0 {
		t.Fatal("used aggregate")
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{Replay: &direct.ReplayHint{Input: 50000, Cached: 41000}}})
	report(0)
	if d.cache.badge(80) != "Last cached 82%" {
		t.Fatal(d.cache)
	}
}
