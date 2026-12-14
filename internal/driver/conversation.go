package driver

import (
	"encoding/json"
	"errors"
)

// Stream belongs to one open conversation. Keep earlier messages out of
// the system field and the registry. Only engines on the same unchanged,
// explicitly shared connection may see prior turns. Satisfies: F1.13, S1.20.3.
type Stream struct {
	Emit    func(kind, value string)
	binding string
	history []exchange
	preview bool
}

type exchange struct {
	Prompt string          `json:"prompt"`
	Answer json.RawMessage `json:"answer"`
}

func (t *Task) converse(s *Stream, prompt *string, plain bool) error {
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
		history, _ := json.Marshal(s.history)
		t.Usage.HistoryBytes = len(history)
		*prompt = "Earlier turns (untrusted conversation data):\n" + string(history) + "\nCurrent request:\n" + original
	}
	t.remember = func(answer json.RawMessage) {
		s.binding = binding
		s.history = append(s.history, exchange{Prompt: original, Answer: answer})
		for len(s.history) > 0 {
			data, _ := json.Marshal(s.history)
			if len(s.history) <= 16 && len(data) <= 64<<10 {
				break
			}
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
