package runtime

import (
	"strings"
	"testing"
)

// A send names the project its teammate answers on, which must be one of
// the teammate's development projects; without one it is the sender's
// task's project if the teammate has it, else the teammate's only one.
// Otherwise the send is refused with what to name, and a teammate with no
// project answers in a copy of none. The instance follows sender,
// recipient, project and thread, so each thread has its copy.
// Verifies: F1.11.
func TestReplyProject(t *testing.T) {
	both := []string{"app", "web"}
	for _, c := range []struct {
		asked, current string
		projects       []string
		project, next  string
	}{
		{"web", "app", both, "web", ""},
		{"api", "app", both, "", "name one of the projects of coder: app, web"},
		{"app", "", nil, "", "coder has no development project; send without project"},
		{"", "web", both, "web", ""},
		{"", "api", []string{"app"}, "app", ""},
		{"", "", both, "", "name one of the projects of coder: app, web"},
		{"", "api", both, "", "name one of the projects of coder: app, web"},
		{"", "app", nil, "", ""},
	} {
		project, next := replyProject("coder", c.asked, c.current, c.projects)
		if project != c.project || next != c.next {
			t.Errorf("%+v: %q %q", c, project, next)
		}
	}
	seen := map[string]bool{}
	for _, key := range [][4]string{{"lead", "coder", "app", ""}, {"lead", "coder", "app", "one"}, {"lead", "coder", "web", "one"},
		{"lead", "helper", "app", "one"}, {"other", "coder", "app", "one"}, {"lead", "coder", "app", "two"}} {
		id := replyInstance(key[0], key[1], key[2], key[3])
		if seen[id] || id != replyInstance(key[0], key[1], key[2], key[3]) {
			t.Fatal("instance", key)
		}
		seen[id] = true
	}
}

// Manager's line that opens a working teammate's reply names who answered,
// its Process and its thread when one was named, then one of four things
// about its copy, and ends by saying what follows is the teammate's.
// Verifies: F1.11.
func TestReplyHead(t *testing.T) {
	const process, change = "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, c := range []struct{ thread, change, want string }{
		{"one", change, "Manager: coder answered as Process " + process + " on thread one; change " + change + " holds what it changed in its copy. What follows is coder's answer, not Manager's."},
		{"one", "none", "Manager: coder answered as Process " + process + " on thread one; nothing changed in its copy. What follows is coder's answer, not Manager's."},
		{"", "unavailable", "Manager: coder answered as Process " + process + "; Manager could not capture the change in its copy. What follows is coder's answer, not Manager's."},
		{"", "", "Manager: coder answered as Process " + process + "; it works in no development copy, so Manager captured no change. What follows is coder's answer, not Manager's."},
	} {
		if got := replyHead("coder", process, c.thread, c.change); got != c.want || strings.Contains(got, "\n") {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}
