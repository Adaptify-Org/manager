package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"manager/internal/direct"
	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestHarnessComposer(t *testing.T) {
	d := &harnessView{session: &direct.Chat{Model: "test-model", Mode: "Live Bash", ID: "session1", Runtime: "GoHand"}, meter: harness.Tokens{Input: 376, Window: 8192, CacheKnown: true, Cached: 120}}
	ch := &centerChat{key: chatKey{actor: "test-model"}, direct: d, editing: true, turns: []chatTurn{{Prompt: "work", Reply: "**Done.**", updates: []string{"Checked the fixture."}}}}
	ch.team.Name = "Live Bash"
	ch.newDraft()
	c := &center{chat: ch}
	for _, w := range []int{38, 60, 96} {
		screen := screenText(t, c, w, 22)
		lines := strings.Split(screen, "\n")
		if !strings.Contains(lines[21], "376 / 8192") || !strings.Contains(screen, "Checked the fixture.") || !strings.Contains(screen, "Done.") || strings.Contains(screen, "**Done.") || !strings.Contains(screen, "Enter send") {
			t.Fatal(screen)
		}
	}
	press(c, "draft\x1b/")
	menu := screenText(t, c, 90, 22)
	if !strings.Contains(menu, "/context restore") || strings.Contains(menu, "/actors") {
		t.Fatal(menu)
	}
	press(c, "help\r")
	if !strings.Contains(screenText(t, c, 90, 22), "GoHand") || !strings.Contains(screenText(t, c, 90, 22), "Ctrl-J newline") {
		t.Fatal("missing help")
	}
	press(c, "\x1big")
	if ch.draft.GetText() != "draftg" {
		t.Fatal("lost draft")
	}
	canceled := false
	ch.editing = false
	ch.run = &centerTask{prompt: "next", cancel: func() { canceled = true }}
	ch.started = time.Now()
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "Inspecting..."}})
	ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Progress: "Inspecting...", Description: "Read fixture", Name: "shell", Input: "cat note"}}})
	running := screenText(t, c, 90, 24)
	// Streaming text must be replaced, not repeated, in Chat. Agent
	// independently displays the public progress note with its action.
	pane, _ := c.panel(90)
	chatNotes, agentNotes := 0, 0
	for _, row := range strings.Split(running, "\n") {
		cells := []rune(row)
		if len(cells) < pane.right {
			continue
		}
		chatNotes += strings.Count(string(cells[:pane.right]), "Inspecting...")
		agentNotes += strings.Count(string(cells[pane.right:]), "Inspecting...")
	}
	if chatNotes != 1 || agentNotes != 1 || !strings.Contains(running, "Now · Read fixture") || strings.Contains(running, "cat note") {
		t.Fatal(running)
	}
	press(c, "i")
	ch.newDraft()
	press(c, "please stop after tests\r")
	queued := screenText(t, c, 90, 24)
	if d.session.Pending() != 0 || len(d.batch.parts) != 1 || !strings.Contains(queued, "Queued · grouping") || !strings.Contains(queued, "please stop after tests") {
		t.Fatal(queued)
	}
	c.handle(tcell.NewEventKey(tcell.KeyUp, 0, 0))
	if d.session.Pending() != 0 || ch.draft.GetText() != "please stop after tests" || strings.Contains(screenText(t, c, 90, 24), "Queued ·") {
		t.Fatal("takeback failed")
	}
	if c.handle(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0)) || !canceled {
		t.Fatal("Ctrl-C quit the session instead of canceling")
	}
}

// Verifies: S2.7.6.
func TestHarnessModelPicker(t *testing.T) {
	ch := &centerChat{direct: &harnessView{session: &direct.Chat{Model: "gpt-6-luna", Mode: "Chat only"}}, editing: true}
	ch.newDraft()
	c := &center{chat: ch}
	paste := func(text string) {
		c.handle(tcell.NewEventPaste(true))
		press(c, text)
		c.handle(tcell.NewEventPaste(false))
	}
	paste("/model Foo/Bar")
	if rows := ch.commands(); len(rows) != 1 || rows[0].name != "model Foo/Bar" {
		t.Fatal(rows)
	}
	press(c, "\x1b/models\r")
	if ch.menu == nil || ch.menu.providerIDs == nil {
		t.Fatal("no manual option when catalog unavailable")
	}
	ch.menu.providerIDs = []string{"Acme/Astra", "gpt-6-luna"}
	if s := screenText(t, c, 80, 20); !strings.Contains(s, "gpt-6-luna · current") {
		t.Fatal(s)
	}
	press(c, "astra")
	if rows := ch.commands(); len(rows) != 1 || rows[0].name != "model Acme/Astra" {
		t.Fatal(rows)
	}
	press(c, "\x1b/model\r")
	paste("gpt-6.3-astra")
	if s := screenText(t, c, 80, 20); !strings.Contains(s, "Use exact ID: gpt-6.3-astra") {
		t.Fatal(s)
	}
	press(c, "\x1b")
	if !ch.editing || ch.menu != nil || ch.direct.session.Model != "gpt-6-luna" || ch.draft.GetText() != "" {
		t.Fatal("cancel changed chat")
	}
}

// Verifies: S2.7.6.
func TestPartnerMessagesWhileWorking(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{prompt: "check this"}
	ch.started = time.Now()
	screen := func() string { return screenText(t, c, 80, 22) }
	if got := screen(); strings.Count(got, "check this") != 1 {
		t.Fatal(got)
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: strings.Repeat("working\n", 40)}})
	press(c, "also look here\r")
	ch.draft.SetText("chỉ đọc\n你好", true)
	press(c, "\r")
	got := screen()
	if !strings.Contains(got, "You · check this") || !strings.Contains(got, "also look here") || !strings.Contains(got, "chỉ đọc") || !strings.Contains(got, "你好") || !strings.Contains(got, "grouping 2 parts") || strings.Count(got, "Queued") != 1 {
		t.Fatal(got)
	}
	c.motion("Up", 3)
	pos := ch.scroll
	press(c, "last message\r")
	if got := screenText(t, c, 38, 11); !strings.Contains(got, "Queued · last message") || !strings.Contains(got, "Message fixture") || ch.scroll != pos || ch.direct.follow {
		t.Fatal(got)
	}
	c.handle(tcell.NewEventKey(tcell.KeyUp, 0, 0))
	if got := screen(); ch.draft.GetText() != "last message" || strings.Count(got, "last message") != 1 || !strings.Contains(got, "also look here") {
		t.Fatal(got)
	}
}

func TestConsecutiveFollowUpsShareLabel(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	ch.run = &centerTask{prompt: "first"}
	check := func(want string) {
		t.Helper()
		ch.layout(60, tcell.StyleDefault)
		var rows []string
		for _, line := range ch.lines {
			rows = append(rows, line.text)
		}
		if got := strings.Join(rows, "\n"); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	for _, text := range []string{"second\nline", "third"} {
		ch.updateHarness(harnessEvent{Update: direct.Update{FollowUp: text}})
	}
	const group = "You\nfirst\nsecond\nline\nthird"
	check(group)
	ch.updateHarness(harnessEvent{Update: direct.Update{Activity: "Reading"}})
	ch.updateHarness(harnessEvent{Update: direct.Update{FollowUp: "fourth"}})
	ch.updateHarness(harnessEvent{Update: direct.Update{FollowUp: "fifth"}})
	check(group + "\n\nfixture\nReading\n\nYou\nfourth\nfifth")
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "Answer"}})
	ch.layout(60, tcell.StyleDefault)
	if ch.lines[len(ch.lines)-2].text != "fixture" || ch.direct.lastMessage != "fifth" {
		t.Fatal("lost reply label or latest preview")
	}
}

// Verifies: S2.7.6.
func TestPartnerPicksUpFollowUp(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{prompt: "check this"}
	ch.started = time.Now()
	ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Progress: "Reading the test."}}})
	press(c, "only read\r")
	screen := func() string { return screenText(t, c, 80, 22) }
	if got := screen(); !strings.Contains(got, "Queued · grouping") || !strings.Contains(got, "only read") {
		t.Fatal(got)
	}
	press(c, "\r") // flush the group at once
	ch.updateHarness(harnessEvent{Update: direct.Update{FollowUp: ch.direct.session.Next()}})
	got := screen()
	if strings.Contains(got, "Queued ·") || strings.Count(got, "only read") != 1 || strings.Index(got, "Reading the test.") > strings.Index(got, "only read") || strings.Count(got, "You") != 2 {
		t.Fatal(got)
	}
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: strings.Repeat("result\n", 40)}})
	if got := screen(); !strings.Contains(got, "You · only read") || strings.Contains(got, "check this") {
		t.Fatal(got)
	}
	c.motion("Home", 0)
	if got := screen(); strings.Count(got, "only read") != 1 || strings.Contains(got, "You ·") {
		t.Fatal(got)
	}
}

// Verifies: S2.7.6.
func TestPartnerBatch(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	d := ch.direct
	press(c, "first\rsecond\r")
	if ch.run != nil || d.session.Pending() != 0 || d.batch.timer == nil {
		t.Fatal("sent early")
	}
	press(c, "unfinished")
	if c.handle(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0)) || ch.draft.GetText() != "first\nsecond\nunfinished" || d.batch.timer != nil {
		t.Fatal("lost draft on cancel")
	}
	ch.newDraft()
	ch.run = &centerTask{prompt: "previous"}
	press(c, "one\rtwo\r")
	c.handle(tcell.NewEventKey(tcell.KeyUp, 0, 0))
	if ch.draft.GetText() != "two" || len(d.batch.parts) != 1 {
		t.Fatal("recall should withdraw only the last sentence")
	}
	press(c, " more\r\r")
	if d.batch.timer != nil || d.session.Pending() != 1 || d.session.Next() != "one\ntwo more" {
		t.Fatal("did not send one combined group")
	}
	press(c, "submitted\rpartial")
	ch.flushMessages()
	if d.session.Next() != "submitted" || ch.draft.GetText() != "partial" {
		t.Fatal("flushed unfinished draft")
	}
}

// Verifies: S2.7.6. Progress must not fade when a tool starts or on resume.
func TestPartnerAgentContrast(t *testing.T) {
	for _, noColor := range []string{"", "1"} {
		t.Setenv("NO_COLOR", noColor)
		a, s := testApp(t)
		s.SetSize(96, 32)
		ch := a.partner.chat
		ch.turns = []chatTurn{{Prompt: "first", updates: []string{"Earlier progress"}, Reply: "Finished reply"}}
		ch.run = &centerTask{prompt: "next"}
		ch.started = time.Now()
		check := func(want ...string) {
			t.Helper()
			a.draw()
			cells, w, h := s.GetContents()
			var rows []string
			for y := 0; y < h; y++ {
				var row strings.Builder
				for _, cell := range cells[y*w : (y+1)*w] {
					_, _, attr := cell.Style.Decompose()
					if attr&tcell.AttrDim != 0 {
						row.WriteRune(' ')
					} else {
						row.WriteString(string(cell.Runes))
					}
				}
				rows = append(rows, row.String())
			}
			for _, msg := range want {
				if !strings.Contains(strings.Join(rows, "\n"), msg) {
					t.Fatalf("missing full-brightness text %q", msg)
				}
			}
		}
		ch.updateHarness(harnessEvent{Update: direct.Update{Text: "Reading now"}})
		check("Earlier progress", "Finished reply", "Reading now", "Writing")
		ch.updateHarness(harnessEvent{Update: direct.Update{Call: &harness.Call{Progress: "Reading now", Description: "Inspect files"}}})
		check("Reading now", "Inspect files")
		ch.updateHarness(harnessEvent{Update: direct.Update{Text: "New reply [link](https://example.org)"}})
		check("Reading now", "New reply", "https://example.org")
	}
}
