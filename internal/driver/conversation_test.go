package driver

import (
	"encoding/json"
	"strings"
	"testing"
)

// Verifies: S1.13.1.
func TestExactReplay(t *testing.T) {
	body := strings.Repeat("α\n", 1024)
	s := Stream{history: []exchange{
		{Prompt: "small", Answer: json.RawMessage(`"first"`)},
		{Prompt: body, Answer: json.RawMessage(`{"value":1}`)},
		{Prompt: body + "!", Answer: json.RawMessage(`"different"`)},
		{Prompt: body, Answer: json.RawMessage(`{"value":2}`)},
		{Prompt: body, Answer: json.RawMessage(`"third"`)},
	}}
	original, _ := json.Marshal(s.history)
	packed, saved := s.replay(true)
	if saved < 1024 || saved+len(packed) != len(original) || strings.Count(packed, referenceGuide) != 1 {
		t.Fatal(saved)
	}
	var turns []exchange
	if err := json.Unmarshal([]byte(packed), &turns); err != nil {
		t.Fatal(err)
	}
	if len(turns) != 5 || turns[3].PromptRef != 2 || turns[4].PromptRef != 2 {
		t.Fatal("wrong reference")
	}
	for i, turn := range turns {
		if turn.PromptRef != 0 {
			turns[i].Prompt = turns[turn.PromptRef-1].Prompt
			turns[i].PromptRef = 0
			turns[i].RefGuide = ""
		}
	}
	if restored, _ := json.Marshal(turns); string(restored) != string(original) {
		t.Fatal("lost prompt or answer")
	}
	if direct, n := s.replay(false); direct != string(original) || n != 0 {
		t.Fatal("mutated history or direct replay")
	}
	s.history = s.history[2:]
	if after, _ := s.replay(true); strings.Count(after, `"prompt_ref":2`) != 1 {
		t.Fatal("stale reference after eviction")
	}
	s.history = s.history[:2]
	if _, n := s.replay(true); n != 0 {
		t.Fatal("near duplicates were merged")
	}
}

// A shorter replay is not a win if it makes an already reusable prefix cold.
// Compare the shared bytes of consecutive history payloads, including when
// references first appear and when the next unrelated turn is appended.
// Verifies: S1.13.1.
func TestReplayCachePrefix(t *testing.T) {
	s := Stream{}
	long := strings.Repeat("sample-\"log\"\n", 350)
	var previousFull, previousPacked string
	for i, prompt := range []string{"first", long, "second", long, "next", long} {
		s.history = append(s.history, exchange{Prompt: prompt, Answer: json.RawMessage(`"ok"`)})
		full, _ := s.replay(false)
		packed, saved := s.replay(true)
		if i >= 3 && saved == 0 {
			t.Fatal("missed duplicate")
		}
		if i > 0 {
			// Only the array terminator moves when a new exchange is appended.
			old := strings.TrimSuffix(previousPacked, "]")
			if !strings.HasPrefix(packed, old) {
				t.Fatalf("invalidated earlier history at turn %d", i+1)
			}
			// The new, uncached suffix must not grow on a compaction turn.
			if len(packed)-len(old) > len(full)-(len(previousFull)-1) {
				t.Fatal("larger suffix")
			}
		}
		previousFull, previousPacked = full, packed
	}
}
