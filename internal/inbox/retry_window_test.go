package inbox

import (
	"fmt"
	"testing"
	"time"
)

// Pin the documented 128-ID receipt window, independently of queue capacity.
// A pending version still protects its ID after the receipt ages out.
func TestInboxRetryWindow(t *testing.T) {
	for _, ack := range []bool{false, true} {
		for _, later := range []int{127, 128} {
			for _, edit := range []bool{false, true} {
				t.Run(fmt.Sprintf("ack=%t/later=%d/edit=%t", ack, later, edit), func(t *testing.T) {
					var q Queue
					now := time.Unix(100, 0)
					send := func(m Message, clear bool) {
						t.Helper()
						if dup, err := q.Notify(m, now); err != nil || dup {
							t.Fatalf("initial send %s: duplicate=%t err=%v", m.ID, dup, err)
						}
						if clear {
							if err := q.Ack(m.ID); err != nil {
								t.Fatal(err)
							}
						}
					}
					original := Message{ID: "seed", Body: "report", Mode: "later"}
					send(original, ack)
					for i := range later {
						send(Message{ID: fmt.Sprint(i), Body: "other"}, true)
					}
					retry := original
					if edit {
						retry.Body = "changed"
					}
					dup, err := q.Notify(retry, now)
					fresh := ack && later == 128
					if edit && !fresh {
						if dup || err == nil || err.Error() != "message_conflict" {
							t.Fatalf("expected conflict: duplicate=%t err=%v", dup, err)
						}
					} else if err != nil || dup != (!fresh) {
						t.Fatalf("want fresh=%t: duplicate=%t err=%v", fresh, dup, err)
					}
					_, items := q.Inspect(now, true)
					if ack && !fresh {
						if len(items) != 0 {
							t.Fatal("acknowledged message requeued", items)
						}
						return
					}
					want := original
					if fresh {
						want = retry
					}
					if len(items) != 1 || items[0] != want {
						t.Fatalf("want only %v; got %v", want, items)
					}
				})
			}
		}
	}
}
