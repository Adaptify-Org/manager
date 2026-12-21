package direct

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"manager/internal/harness"
)

func TestClaudeDeskFollowsExchanges(t *testing.T) {
	view := harness.View{Context: harness.Context{{Prompt: "earlier", Answer: "done"}}}
	data, err := encodeClaudeReplay(view, "1-3,5", "my note", "now")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if a, o, b, c := strings.Index(s, "earlier"), strings.Index(s, `"omitted_exchanges":"1-3,5"`), strings.Index(s, "my note"), strings.Index(s, "current_user_request"); a < 0 || !(a < o && o < b && b < c) {
		t.Fatal(s)
	}
	if data, _ = encodeClaudeReplay(view, "", "", "now"); strings.Contains(string(data), "working_desk") || strings.Contains(string(data), "omitted_exchanges") {
		t.Fatal("empty desk sent")
	}
}

func TestArchiveIsSearchableCopy(t *testing.T) {
	a := &archiveFile{history: harness.Context{
		{Prompt: "one", Answer: "first", Results: []harness.Result{{Call: harness.Call{Name: "shell", Input: "ls", ID: "c1"}, Output: "needle <x>"}}},
		{BoardEvent: true, Prompt: "board-private", Answer: "x"},
		{Prompt: "two", Answer: "second"},
	}}
	path := a.path()
	raw, err := os.ReadFile(path)
	if err != nil || path != a.path() {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var last struct {
		N      int
		Prompt string
	}
	if len(lines) != 2 || !strings.Contains(lines[0], "needle <x>") || strings.Contains(string(raw), "board-private") || json.Unmarshal([]byte(lines[1]), &last) != nil || last.N != 2 || last.Prompt != "two" {
		t.Fatal(string(raw))
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0400 {
		t.Fatal("writable archive")
	}
	a.remove()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("archive left behind")
	}
}

func TestNativeWorkingViewKeepsExchanges(t *testing.T) {
	history := harness.Context{
		{Prompt: "ok", Answer: "dropped answer"},
		{Prompt: "build it", Answer: "built", Results: []harness.Result{
			{Call: harness.Call{Name: "shell", Input: "make", ID: "k1", Progress: "Building."}, Output: "big log"},
			{Call: harness.Call{Name: "shell", Input: "ls", ID: "k2"}, Output: "files"}}},
		{Prompt: "ok", Answer: "final"},
	}
	items := `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"summary of early work"}]},
{"type":"message","role":"user","content":[{"type":"input_text","text":"<project_instructions>x</project_instructions>\n\nbuild it"}]},
{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Building."}]},
{"type":"function_call","name":"bash","call_id":"k1","arguments":"make"},
{"type":"function_call_output","call_id":"k1","output":"big log"},
{"type":"message","role":"assistant","content":[{"type":"output_text","text":"built"}]},
{"type":"message","role":"user","content":"ok\n\n<working_desk note=\"n\">\nd\n</working_desk>"},
{"type":"message","role":"assistant","content":"final"}]`
	kept, note, err := nativeWorkingView(items, history)
	if err != nil || len(kept) != 2 || kept[0].Prompt != "build it" || len(kept[0].Results) != 1 || kept[0].Results[0].Call.ID != "k1" || kept[1].Answer != "final" {
		t.Fatal(kept, err)
	}
	if !strings.Contains(note, "summary of early work") || strings.Contains(note, "big log") || strings.Contains(note, "built") || strings.Contains(note, "Building.") {
		t.Fatal(note)
	}
	var h harness.Harness
	if err := h.Resume(harness.Transcript{History: history, Hidden: len(history), Edited: kept, Note: note}); err != nil {
		t.Fatal(err)
	}
}

func TestOmittedExchanges(t *testing.T) {
	x := func(p, a string) harness.Exchange { return harness.Exchange{Prompt: p, Answer: a} }
	history := harness.Context{x("a", "1"), x("ok", "2"), {BoardEvent: true, Prompt: "b", Answer: "b"}, x("ok", "2"), x("c", "4"), x("d", "5"), x("e", "6")}
	for want, view := range map[string]harness.Context{
		"":      slices.DeleteFunc(slices.Clone(history), func(x harness.Exchange) bool { return x.BoardEvent }),
		"1-6":   {},
		"3,5-6": {x("c", "4"), x("ok", "2"), x("a", "1")},
		"1-3":   {x("c", "4"), x("d", "5"), x("e", "6")},
	} {
		if got := omittedExchanges(history, view); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestClaudeReplayPartsExtend(t *testing.T) {
	x := func(p, a string) harness.Exchange {
		return harness.Exchange{Prompt: p, Answer: a, Results: []harness.Result{{Call: harness.Call{Name: "shell", Input: `echo "<a>,"`, ID: p}, Output: `"completed_exchanges":[{`}}}
	}
	view := harness.View{Note: `n "completed_exchanges":[`, Context: harness.Context{x("one", "1"), x("two", "2")}}
	first, err := claudeReplayParts(view, "1-3", "desk v1", "three")
	whole, _ := encodeClaudeReplay(view, "1-3", "desk v1", "three")
	if err != nil || len(first) != 3 || strings.Join(first, "") != string(whole) {
		t.Fatal(first, err)
	}
	view.Context = append(view.Context, x("three", "3"))
	next, _ := claudeReplayParts(view, "1-3", "desk v2", "four")
	if len(next) != 4 || !slices.Equal(next[:2], first[:2]) {
		t.Fatal("saved exchanges are not a stable prefix")
	}
	line, err := claudeInput(next, nil, true)
	var in struct {
		Message struct {
			Content []struct {
				Text  string
				Cache *struct{ TTL string } `json:"cache_control"`
			}
		}
	}
	if err != nil || json.Unmarshal(line, &in) != nil || len(in.Message.Content) != 4 {
		t.Fatal(err)
	}
	for i, b := range in.Message.Content {
		if (b.Cache != nil) != (i == 2) || b.Text != next[i] {
			t.Fatal("marker is not on the last saved exchange")
		}
	}
	if line, _ = claudeInput(next, nil, false); strings.Contains(string(line), "cache_control") {
		t.Fatal("marker kept after a rejection")
	}
	if one, _ := claudeReplayParts(harness.View{}, "", "d", "p"); len(one) != 1 {
		t.Fatal(one)
	}
}
