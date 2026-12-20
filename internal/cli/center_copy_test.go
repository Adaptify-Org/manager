package cli

import (
	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
	"strings"
	"testing"
	"time"
)

// Verifies: S2.7.6. Copy the message, not the page or the latest turn.
func TestNormalCopyAcrossPages(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	long := "## First\n\n" + strings.Repeat("**hello** 界 and `literal`\n", 200) + "\n```go\n\tlast()\n```"
	prompt := strings.Repeat("my question\n", 90)
	ch.turns = []chatTurn{{Prompt: prompt, Reply: long}, {Prompt: "next", Reply: "last answer"}}
	ch.direct.dock = &signatureView{page: "context", live: true}
	ch.draft.SetText("preserve", true)
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	check := func(want string) {
		t.Helper()
		a.draw()
		before := ch.scroll
		paneType(a, "c")
		if got := string(s.GetClipboardData()); got != want || ch.scroll != before || ch.draft.GetText() != "preserve" || ch.editing {
			t.Fatalf("wrong clipboard: got %d bytes want %d at row %d", len(got), len(want), before)
		}
	}
	check("last answer")
	ch.direct.follow = false
	for _, w := range []int{38, 80, 144} {
		s.SetSize(w, 22)
		a.draw()
		ch.scroll = 20
		check(prompt)
		ch.scroll = 150
		check(long)
	}
	s.SetClipboard(nil)
	focusClick(t, a, "c")
	if string(s.GetClipboardData()) != long {
		t.Fatal("mouse did not copy original Markdown")
	}
	ch.run = &centerTask{status: "Writing", prompt: "new"}
	ch.started = time.Now()
	ch.updateHarness(harnessEvent{Update: direct.Update{Text: "**streaming**"}})
	check(long)
	ch.direct.follow = true
	check("**streaming**")
	paneType(a, "ic")
	if ch.draft.GetText() != "preservec" {
		t.Fatal("c intercepted during typing")
	}
}
