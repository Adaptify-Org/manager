package cli

import (
	"github.com/gdamore/tcell/v2"
	"testing"
)

func TestMessagingPasteStaysLocal(t *testing.T) {
	for _, tc := range []struct{ prefix, paste, query string }{
		{"", "/connect pair builder", "connect pair builder"},
		{"", "/connect pair reviewer\r", "connect pair reviewer"},
		{"/", "connect pair builder", "connect pair builder"},
		{"/connect ", "pair builder\r", "connect pair builder"},
		{"", "/reply", "reply"},
		{"", "/connect pair builder\ry", ""},
		{"explain ", "/connect pair builder", ""},
	} {
		a, _ := testApp(t)
		c := a.partner
		ch := c.chat
		press(c, tc.prefix)
		c.handle(tcell.NewEventPaste(true))
		press(c, tc.paste)
		c.handle(tcell.NewEventPaste(false))
		if tc.query != "" {
			if ch.menu == nil || ch.menu.query != tc.query || ch.draft.GetText() != "" {
				t.Fatalf("paste %q did not stay in menu", tc.paste)
			}
			press(c, "\x1b")
		} else if ch.menu != nil || ch.draft.GetText() == "" {
			t.Fatalf("ordinary paste lost: %q", tc.paste)
		}
		if ch.run != nil || ch.direct.link != nil || ch.inspect != nil || len(ch.direct.batch.parts) > 0 || len(ch.direct.commands) > 0 {
			t.Fatal("paste took action without review")
		}
	}
}
