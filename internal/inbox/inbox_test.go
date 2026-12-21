package inbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Verifies: S1.7.2.
func TestBatch(t *testing.T) {
	var q Queue
	start := time.Unix(100, 0)
	send := func(id, key, mode, topic string, elapsed int) {
		t.Helper()
		m := Message{ID: id, Key: key, Body: "body-" + id, Mode: mode, Topic: topic}
		for _, retry := range []bool{false, true} {
			duplicate, err := q.Notify(m, start.Add(time.Duration(elapsed)*time.Second))
			if err != nil || duplicate != retry {
				t.Fatal(duplicate, err)
			}
		}
	}
	send("one", "index", "later", "files", 0)
	send("two", "index", "later", "files", 9)
	send("chat", "", "later", "chat", 9)
	now := start.Add(9 * time.Second)
	if s, _ := q.Inspect(now, false); s.Ready != 0 || s.Pending != 2 {
		t.Fatal(s)
	}
	if q.SetWatch(Watch{Topic: "files", Count: 2, AfterSeconds: 10}) != nil || q.Ack("one") == nil {
		t.Fatal("invalid watch or stale acknowledgement")
	}
	send("urgent", "", "now", "chat", 9)
	if s, m := q.Inspect(now, false); s.Ready != 1 || m[0].ID != "urgent" || s.Urgent != 1 {
		t.Fatal(s, m)
	}
	if s, m := q.Inspect(now.Add(time.Second), false); s.Ready != 2 || m[0].ID != "two" {
		t.Fatal("replacement postponed the deadline", s, m)
	}
	send("three", "", "later", "files", 9)
	first := q.Claim("run", now, false)
	if !strings.Contains(first, "body-three") || !strings.Contains(first, "body-two") || strings.Contains(first, "body-chat") {
		t.Fatal(first)
	}
	if q.Claim("other", now, false) != "" {
		t.Fatal("delivered twice")
	}
	send("new", "", "now", "chat", 9)
	next := q.Claim("run", now, false)
	if !strings.Contains(next, "body-new") || strings.Contains(next, "body-two") {
		t.Fatal("tool replayed prompt messages", next)
	}
	send("replacement", "index", "later", "files", 10)
	q.Reconcile(func(string) string { return "succeeded" })
	if s, m := q.Inspect(now, true); s.Pending != 2 || m[0].ID != "replacement" || m[1].ID != "chat" {
		t.Fatal("an old claim removed a new version", s, m)
	}
	if q.Claim("failed", now, true) == "" {
		t.Fatal("no manual batch")
	}
	q.Reconcile(func(string) string { return "failed" })
	if q.Claim("abandoned", now, true) == "" {
		t.Fatal("failed Process consumed messages")
	}
	q.Reconcile(func(string) string { return "" })
	if err := q.Ack("replacement"); err != nil {
		t.Fatal(err)
	}
	if err := q.SetWatch(Watch{}); err != nil || q.Claim("later", now.Add(time.Hour), false) != "" {
		t.Fatal("manual reset failed")
	}
}

// A newer version published during a failed turn must inherit the older
// version's urgency, even when a manual watch is in effect.
// Verifies: S1.7.2.
func TestFailedUpdate(t *testing.T) {
	var q Queue
	now := time.Now()
	if _, err := q.Notify(Message{ID: "one", Key: "index", Body: "old", Mode: "now"}, now); err != nil {
		t.Fatal(err)
	}
	if q.Claim("run", now, false) == "" {
		t.Fatal("empty claim")
	}
	for _, id := range []string{"two", "three"} {
		if _, err := q.Notify(Message{ID: id, Key: "index", Body: "new"}, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	q.Reconcile(func(string) string { return "failed" })
	if s, items := q.Inspect(now, false); s.Ready != 1 || s.Urgent != 1 || items[0].ID != "three" {
		t.Fatal(s, items)
	}
}

// Verifies: S1.7.2.
func TestBounds(t *testing.T) {
	var q Queue
	for _, w := range []Watch{{Count: -1}, {Count: 65}, {AfterSeconds: -1}, {Topic: "../"}} {
		if q.SetWatch(w) == nil {
			t.Fatal(w)
		}
	}
	// A wait of any length the application chooses is kept.
	if q.SetWatch(Watch{AfterSeconds: 30 * 24 * 60 * 60}) != nil || q.SetWatch(Watch{}) != nil {
		t.Fatal("refused a long wait")
	}
	for _, m := range []Message{{Body: "missing id"}, {ID: "1", Body: " "}, {ID: "2", Body: "a", Mode: "other"}} {
		if _, err := q.Notify(m, time.Now()); err == nil {
			t.Fatal(m)
		}
	}
	// One message has no bound of its own: it may take the whole queue.
	// One that alone passes the queue's bound is too large, on every
	// retry, while a full queue says inbox_full.
	for range 2 {
		if _, err := q.Notify(Message{ID: "long", Body: strings.Repeat("x", maxBytes+1)}, time.Now()); err == nil || err.Error() != "message_too_large" {
			t.Fatal(err)
		}
	}
	whole := Message{ID: "fits", Body: strings.Repeat("x", maxBytes-64)}
	if fits([]entry{{Update: whole}}) == false {
		t.Fatal("the test message does not fit alone")
	}
	if _, err := q.Notify(whole, time.Now()); err != nil || q.Ack("fits") != nil {
		t.Fatal("refused a message that fits alone", err)
	}
	if _, err := q.Notify(Message{ID: "whole", Body: strings.Repeat("x", 4096)}, time.Now()); err != nil || q.Ack("whole") != nil {
		t.Fatal("refused a message past the old 1 KiB", err)
	}
	for i := 0; i < 8; i++ {
		_, err := q.Notify(Message{ID: string(rune('a' + i)), Body: strings.Repeat("a", 1024)}, time.Now())
		if (err != nil) != (i == 7) {
			t.Fatal(i, err)
		}
	}
	if len(q.Entries) != 7 {
		t.Fatal("dropped a message on overflow")
	}
	file := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file); err == nil {
		t.Fatal("invalid data accepted")
	}
	link := file + ".link"
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(link); err == nil {
		t.Fatal("followed symlink")
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file); err == nil {
		t.Fatal("public inbox")
	}
}
