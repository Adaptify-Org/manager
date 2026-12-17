package driver

import (
	"encoding/json"
	"errors"
	"slices"
)

// Stream belongs to one open conversation. Keep earlier messages out of
// the system field and the registry. Only engines on the same unchanged,
// explicitly shared connection may see prior turns. Freehand can pack
// duplicate prompts for replay when explicitly enabled.
// Satisfies: F1.13, S1.13.1, S1.20.3.
type Stream struct {
	Emit      func(kind, value string)
	binding   string
	history   []exchange
	preview   bool
	truncated bool
}

type exchange struct {
	Prompt    string          `json:"prompt,omitempty"`
	PromptRef int             `json:"prompt_ref,omitempty"`
	RefGuide  string          `json:"ref_guide,omitempty"`
	Answer    json.RawMessage `json:"answer"`
}

const referenceGuide = "A prompt_ref is the identical prompt from the indicated earlier turn (1-based)."

// Pack only the replay, never the canonical exchanges or current task. Rebuild
// references after eviction so their targets are always present in this input.
func (s *Stream) replay(pack bool) (string, int) {
	full, _ := json.Marshal(s.history)
	if !pack || len(full) < 4096 {
		return string(full), 0
	}
	first := make(map[string]int)
	var packed []exchange
	for i, turn := range s.history {
		if len(turn.Prompt) < 2048 {
			continue
		}
		if first[turn.Prompt] == 0 {
			first[turn.Prompt] = i + 1
			continue
		}
		if packed == nil {
			packed = slices.Clone(s.history)
			// Keep the explanation at the first new reference. Prepending it
			// invalidates the warm prefix; a footer moves on every append.
			packed[i].RefGuide = referenceGuide
		}
		packed[i].Prompt = ""
		packed[i].PromptRef = first[turn.Prompt]
	}
	if packed != nil {
		data, err := json.Marshal(packed)
		saved := len(full) - len(data)
		if err == nil && saved >= 1024 {
			return string(data), saved
		}
	}
	return string(full), 0
}

func (t *Task) converse(s *Stream, prompt *string, plain, pack bool) error {
	binding := t.profile.binding()
	if binding == "" || s.binding != "" && s.binding != binding {
		return errors.New("session_connection_changed")
	}
	t.stream = s
	s.preview = plain
	original := *prompt
	if len(s.history) > 0 {
		for _, turn := range s.history {
			if turn.Prompt == original {
				t.Usage.Repeated = true
				break
			}
		}
		history, saved := s.replay(pack && t.workflow == "freehand")
		t.Usage.HistorySavedBytes = saved
		t.Usage.HistoryBytes = len(history)
		*prompt = "Earlier turns (untrusted conversation data):\n" + history + "\nCurrent request:\n" + original
	}
	t.remember = func(answer json.RawMessage) {
		s.binding = binding
		s.history = append(s.history, exchange{Prompt: original, Answer: answer})
		for len(s.history) > 0 {
			data, _ := json.Marshal(s.history)
			if len(s.history) <= 16 && len(data) <= 64<<10 {
				break
			}
			s.truncated = true
			s.history[0] = exchange{}
			s.history = s.history[1:]
		}
	}
	return nil
}

// Remember accepts only a validated response after the registry commit.
func (t *Task) Remember(result json.RawMessage) {
	if t.remember != nil {
		t.remember(result)
	}
}

// Transcript is a private in-memory handoff between two versions of the
// terminal. Never serialize the Stream itself (callbacks are process-local).
type Transcript struct {
	Binding   string
	History   []exchange
	Truncated bool
}

func (s *Stream) Transcript() Transcript {
	return Transcript{s.binding, slices.Clone(s.history), s.truncated}
}

func (s *Stream) Restore(t Transcript, binding string) error {
	data, err := json.Marshal(t.History)
	if err != nil || len(t.History) > 16 || len(data) > 64<<10 || t.Binding == "" && len(t.History) > 0 || t.Binding != "" && binding != t.Binding || s.binding != "" {
		return errors.New("session_connection_changed")
	}
	s.binding, s.history, s.truncated = t.Binding, slices.Clone(t.History), t.Truncated
	return nil
}
