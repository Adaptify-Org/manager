// Verifies: S2.7.6.
package cli

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestClearReview(t *testing.T) {
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.turns = []chatTurn{{Prompt: "old", Reply: "answer"}}
	ch.draft.SetText("private draft", true)
	press(c, "\x1b/clear\r")
	a.draw()
	if ch.inspect == nil || !ch.inspect.clearChat || ch.dialog().title != "Clear chat?" || !strings.Contains(ch.direct.inspection, "/sessions") {
		t.Fatal("missing confirmation")
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "y")
	c.handle(tcell.NewEventPaste(false))
	if ch.inspect == nil || ch.inspect.notice != "" {
		t.Fatal("paste confirmed")
	}
	press(c, "\r")
	if ch.inspect != nil || ch.editing || ch.draft.GetText() != "private draft" || len(ch.turns) != 1 {
		t.Fatal("default must cancel")
	}
	ch.direct.session.ID = "ephemeral"
	press(c, "/clear\r")
	if !strings.Contains(ch.direct.inspection, "cannot be restored") {
		t.Fatal("missing ephemeral warning")
	}
	ch.direct.session.Queue("new")
	press(c, "y")
	if ch.inspect == nil || ch.inspect.notice == "" || ch.direct.session.TakeBack() != "new" {
		t.Fatal("late prompt not protected")
	}
	press(c, "\x1b")
	ch.run = &centerTask{status: "Working"}
	ch.started = time.Now()
	press(c, "/clear\r")
	if ch.menu == nil || len(ch.commands()) != 0 || len(ch.direct.commands) > 0 || ch.run == nil {
		t.Fatal("clear queued while working")
	}
}
func TestEffortAndClearInput(t *testing.T) {
	for _, name := range []string{"clear", "effort low", "effort max", "effort invalid"} {
		for _, how := range []string{"typed", "draft", "paste"} {
			t.Run(how+name, func(t *testing.T) {
				a, _ := testApp(t)
				c := a.partner
				ch := c.chat
				switch how {
				case "draft":
					ch.draft.SetText("/"+name, true)
				case "paste":
					c.handle(tcell.NewEventPaste(true))
					press(c, "/"+name+"\r")
					c.handle(tcell.NewEventPaste(false))
					if ch.menu == nil || ch.inspect != nil {
						t.Fatal("paste triggered action")
					}
				case "typed":
					press(c, "/"+name)
				}
				press(c, "\r")
				if len(ch.direct.batch.parts) > 0 || ch.run != nil || ch.draft.GetText() != "" {
					t.Fatal("command escaped to chat")
				}
				switch name {
				case "clear":
					if ch.inspect == nil || !ch.inspect.clearChat {
						t.Fatal("no review")
					}
				case "effort low", "effort max":
					if !strings.Contains(c.notice, "unavailable") {
						t.Fatal(c.notice)
					}
				default:
					if ch.menu == nil || len(ch.commands()) != 0 {
						t.Fatal("bad effort accepted")
					}
				}
			})
		}
	}
	a, _ := testApp(t)
	c := a.partner
	ch := c.chat
	ch.run = &centerTask{status: "Working"}
	ch.started = time.Now()
	press(c, "/effort medium\r")
	if !slices.Equal(ch.direct.commands, []string{"effort medium"}) || ch.direct.session.Pending() != 0 {
		t.Fatal("not queued locally")
	}
	press(c, "/unqueue\r")
	if len(ch.direct.commands) != 0 {
		t.Fatal("queue not removed")
	}
	ch.run = nil
	press(c, "//clear\r")
	if ch.direct.batch.take() != "/clear" {
		t.Fatal("literal slash intercepted")
	}
}
