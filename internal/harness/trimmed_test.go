package harness

import (
	"strings"
	"testing"
)

func TestTrimmedStub(t *testing.T) {
	long := strings.Repeat("log line\n", 100)
	history := Context{{Prompt: "p", Answer: "a", Results: []Result{{Call{Name: "shell", Input: "make", ID: "1"}, long}}}}
	item := func(out string) Context {
		return Context{{Prompt: "p", Answer: "a", Results: []Result{{Call{Name: "shell", Input: "make", ID: "1"}, out}}}}
	}
	for out, want := range map[string]bool{
		long:                                   true,
		"[trimmed] build log, 3 failures":      true,
		"exit=0\nall passed":                   false,
		"[trimmed] two\nlines":                 false,
		"[trimmed]" + strings.Repeat("x", 300): false,
	} {
		if matchesHistory(item(out), history) != want {
			t.Errorf("%.30q: want %v", out, want)
		}
	}
	other := item("[trimmed] x")
	other[0].Results[0].Call.Input = "rm -rf"
	if matchesHistory(other, history) {
		t.Error("stub changed the recorded call")
	}
}
