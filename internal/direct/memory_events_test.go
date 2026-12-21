package direct

import "testing"

func TestMemoryNotice(t *testing.T) {
	for _, text := range []string{"", "oom 1\noom_group_kill 1\n", "oom_kill -1", "oom_kill x", "oom_kill 3\noom_kill 4", "oom_kill 2 4", "oom_kill 18446744073709551616"} {
		if _, ok := parseMemoryKills(text); ok {
			t.Errorf("accepted %q", text)
		}
	}
	before, ok := parseMemoryKills("max 55\noom 3\noom_kill 2\noom_group_kill 0\n")
	if !ok || before != 2 {
		t.Fatal(before, ok)
	}
	for _, got := range []string{memoryNotice(2, true, 2, true), memoryNotice(2, true, 1, true), memoryNotice(2, false, 4, true), memoryNotice(2, true, 4, false)} {
		if got != "" {
			t.Fatal(got)
		}
	}
	if got := memoryNotice(2, true, 4, true); got != "\n[environment: out-of-memory kills in this cgroup during command: 2; process unknown]" {
		t.Fatal(got)
	}
}
