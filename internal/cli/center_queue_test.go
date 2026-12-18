package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// Verifies: S2.7.6. A batch should not shrink into a single truncated line
// when the timer releases it to the worker.
func TestPartnerQueueTransition(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{prompt: "current work", status: "Reading files"}
	ch.started = time.Now()
	press(c, "check the docs\rthen the tests\r")
	screen := func() string { return screenText(t, c, 80, 22) }
	before := screen()
	if strings.Count(before, "Queued") != 1 || !strings.Contains(before, "grouping 2 parts") || !strings.Contains(before, "Enter now") {
		t.Fatal(before)
	}
	ch.flushMessages()
	after := screen()
	if !strings.Contains(after, "1 waiting") || strings.Contains(after, "Enter now") || strings.Count(after, "↑ recall") != 1 {
		t.Fatal(after)
	}
	for _, msg := range []string{"check the docs", "then the tests", "Message fixture"} {
		if !strings.Contains(after, msg) || strings.Index(before, msg) != strings.Index(after, msg) {
			t.Fatalf("%q moved or missing\n%s\n%s", msg, before, after)
		}
	}
	press(c, "no edits\r")
	mixed := screen()
	for _, text := range []string{"1 waiting · grouping", "• check the docs", "then the tests", "+ no edits"} {
		if !strings.Contains(mixed, text) {
			t.Fatal(mixed)
		}
	}
	c.handle(tcell.NewEventKey(tcell.KeyUp, 0, 0))
	if ch.draft.GetText() != "no edits" || ch.direct.session.Next() != "check the docs\nthen the tests" {
		t.Fatal("preview changed delivery or recall")
	}
}

// Verifies: S2.7.6.
func TestPartnerQueueOverflow(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	ch.run = &centerTask{prompt: "current work", status: "Reading files"}
	ch.started = time.Now()
	ch.direct.session.Queue("older message")
	ch.direct.session.Queue(strings.Repeat("你好", 50) + "\nđọc tiếp\nlast message")
	ch.direct.dock = &signatureView{page: "context", live: true}
	for _, size := range [][2]int{{38, 11}, {80, 22}, {132, 28}} {
		got := screenText(t, a.partner, size[0], size[1])
		if !strings.Contains(got, "last message") || !strings.Contains(got, "Message fixture") || strings.Contains(got, "older message") {
			t.Fatal(got)
		}
		if size[0] >= 80 && (!strings.Contains(got, "2 waiting · …") || !strings.Contains(got, "đọc tiếp") || !strings.Contains(got, "live inspection")) {
			t.Fatal(got)
		}
	}
	q := ch.direct.previewQueue(39, 3)
	if !q.hidden || len(q.rows) != 3 {
		t.Fatal(q)
	}
	for _, row := range q.rows {
		if uniseg.StringWidth(row) > 36 {
			t.Fatal("overflow", row)
		}
	}
	if ch.direct.session.Pending() != 2 {
		t.Fatal("preview consumed queue")
	}
}
