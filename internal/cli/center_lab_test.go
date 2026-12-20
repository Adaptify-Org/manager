package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

const sampleLabRun = `{"name":"return","at":"2026-12-18T14:50:00Z","ok":true,"checks":[{"pass":true}],"metrics":{"surfaced":2},"notes":["test\u001b[0m"],"state":{"private":"not-for-panel"}}`
const sampleLabFile = "bin/lab/2026-12-18T14-50-00.000Z-00000001.return.json"

func TestLabPanelDuringTurn(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("bin/lab", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sampleLabFile, []byte(sampleLabRun), 0600); err != nil {
		t.Fatal(err)
	}
	a, s := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	ch.run = &centerTask{prompt: "request", status: "Waiting"}
	ch.started = time.Now()
	press(c, "/lab\r")
	if d.panelTab() != labTab || d.lab.pending == nil || len(d.commands) > 0 {
		t.Fatal("lab missing or queued")
	}
	finish := func() {
		t.Helper()
		select {
		case text := <-d.lab.pending:
			d.lab.text = text
			d.lab.pending = nil
		case <-time.After(2 * time.Second):
			t.Fatal("no results")
		}
	}
	finish()
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "streamed result"}})
	for _, w := range []int{80, 120, 79, 100} {
		text := screenText(t, c, w, 24)
		if !strings.Contains(text, "return  PASS") || !strings.Contains(text, "surfaced: 2") || strings.Contains(text, "streamed result") != (w >= 80) {
			t.Fatal(text)
		}
	}
	s.SetSize(100, 24)
	a.draw()
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	a.draw()
	if ch.inspect != nil || d.dock == nil || d.panelTab() != labTab {
		t.Fatal("Esc failed to keep lab mounted")
	}
	ch.draft.SetText("draft", true)
	if err := os.WriteFile(sampleLabFile, []byte(strings.Replace(sampleLabRun, "true", "false", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	d.lab.refresh()
	finish()
	if got := screenText(t, c, 100, 24); !strings.Contains(got, "return  FAIL") || !strings.Contains(got, "draft") {
		t.Fatal(got)
	}
	for _, tab := range []int{agentTab, boardTab, labTab, agentTab, labTab} {
		a.draw()
		p, _ := c.panel(100)
		a.click(p.right+tab*9+1, 1)
		a.draw()
		if d.panelTab() != tab || ch.draft.GetText() != "draft" {
			t.Fatalf("switch to %d failed, got %d", tab, d.panelTab())
		}
		if d.lab.pending != nil {
			finish()
		}
	}
}

func TestLabReaderBoundaries(t *testing.T) {
	t.Chdir(t.TempDir())
	if !strings.Contains(labResults(), "No local") {
		t.Fatal("missing results")
	}
	if err := os.MkdirAll("bin/lab", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sampleLabFile, []byte(sampleLabRun), 0600); err != nil {
		t.Fatal(err)
	}
	if got := labResults(); strings.ContainsAny(got, "\x1b") || strings.Contains(got, "not-for-panel") || !strings.Contains(got, "test") {
		t.Fatal(got)
	}
	newer := strings.Replace(sampleLabFile, "00000001", "00000002", 1)
	if err := os.Symlink("../../"+sampleLabFile, newer); err != nil {
		t.Fatal(err)
	}
	if got := labResults(); !strings.Contains(got, "unreadable") || strings.Contains(got, "PASS") {
		t.Fatal(got)
	}
	if err := os.Remove(newer); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := labResults(); !strings.Contains(got, "unreadable") || strings.Contains(got, "PASS") {
		t.Fatal(got)
	}
}
