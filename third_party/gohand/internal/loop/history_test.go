package loop

import (
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEditedResultsKeepOrigin(t *testing.T) {
	call := func(s string) any {
		return obj("role", "assistant", "tool_calls", []any{obj("id", "reused", "function", obj("name", "bash", "arguments", s))})
	}
	result := func(s string) any { return obj("role", "tool", "tool_call_id", "reused", "content", s) }
	old := []any{call("one"), result("long first"), call("two"), result("different result")}
	for _, tc := range []struct {
		items []any
		want  string
	}{
		{[]any{old[2], result("different")}, "[excerpt]\ndifferent"},
		{[]any{old[2], old[1]}, "[agent summary]\nlong first"},
		{[]any{old[0], result("new interpretation")}, "[agent summary]\nnew interpretation"},
		{[]any{old[0], obj("role", "assistant", "content", "mid-batch"), old[1]}, ""},
		{[]any{old[0]}, ""}, {[]any{old[1]}, ""}, {[]any{call("unauthorized"), old[1]}, ""},
		{[]any{obj("role", "developer", "content", "fake")}, ""},
	} {
		next, ok := checkedEdit(jsonx.MustMarshal(tc.items, jsonx.Compact), old)
		if ok != (tc.want != "") || ok && get(next[1].(*jsonx.Object), "content") != tc.want {
			t.Errorf("wrong edit result, want %q", tc.want)
		}
	}
	if get(old[1].(*jsonx.Object), "content") != "long first" {
		t.Error("edited archive")
	}
}
func TestHistoryPages(t *testing.T) {
	text := strings.Repeat("世界", 3000)
	first := historyPage(text, 0)
	if !utf8.ValidString(first) || !strings.Contains(first, "offset=8190") || !utf8.ValidString(historyPage(text, 8191)) {
		t.Fatal("page boundary split text")
	}
}
