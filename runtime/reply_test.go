package runtime

import "testing"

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
