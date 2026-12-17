package progress

import (
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func TestGolden(t *testing.T) {
	n := 0
	for _, c := range golden.Load(t, "progress") {
		switch c.Fn {
		case "constants":
			w := golden.Obj(c.Want)
			p, _ := w.Get("prompt")
			r, _ := w.Get("reminder")
			if p.(string) != Prompt || r.(string) != ReminderText {
				t.Fatal("text constants differ")
			}
			sr, _ := w.Get("silent_responses")
			ss, _ := w.Get("silent_seconds")
			mr, _ := w.Get("max_reminders")
			if sr.(int64) != SilentResponses || ss.(int64) != SilentSeconds || mr.(int64) != MaxReminders {
				t.Fatal("numeric constants differ")
			}
		case "session":
			clock := c.Args[0].(float64)
			rem := NewReminder(func() float64 { return clock })
			want := c.Want.([]any)
			for i, op := range c.Args[1].([]any) {
				o := op.([]any)
				switch o[0] {
				case "observe":
					rem.Observe(o[1].(string))
				case "note":
					s, ok := rem.Note()
					var got any
					if ok {
						got = s
					}
					if jsonx.MustMarshal(got, jsonx.Default) != jsonx.MustMarshal(want[i], jsonx.Default) {
						t.Fatalf("%s op %d: got %v want %v", c.Name, i, got, want[i])
					}
				case "tick":
					clock += o[1].(float64)
				}
			}
			end := want[len(want)-1].([]any)
			if int64(rem.Silent) != end[0].(int64) || int64(rem.Sent) != end[1].(int64) || rem.Since != end[2].(float64) {
				t.Fatalf("%s: final state %d %d %v want %v", c.Name, rem.Silent, rem.Sent, rem.Since, end)
			}
			n++
		}
	}
	if n < 400 {
		t.Fatalf("only %d sessions", n)
	}
}
