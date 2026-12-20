package harness

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A fold replaces a prefix in the model's view, never in the transcript.
type fold struct {
	through int
	edited  Context
	note    string
}

// View is a snapshot of the completed exchanges sent to the next decision.
// Note is an assistant observation, not an instruction or a new user turn.
type View struct {
	Context Context
	Note    string
}

// Bytes measures replayed text only, not tokens, tool schemas or API framing.
func (v View) Bytes() int {
	n := len(v.Note)
	for _, x := range v.Context {
		n += len(x.Prompt) + len(x.Answer)
		for _, r := range x.Results {
			n += len(r.Call.Name) + len(r.Call.Input) + len(r.Call.Description) + len(r.Call.Progress) + len(r.Output)
		}
	}
	return n
}

func (f fold) view(history Context) View {
	visible := slices.Concat(f.edited, history[f.through:])
	for i := range visible {
		visible[i].Results = slices.Clone(visible[i].Results)
	}
	return View{Context: visible, Note: f.note}
}

func (h *Harness) View() View { return h.fold.view(h.Context) }
func (h *Harness) Restore() {
	if h.fold.through > 0 || h.fold.edited != nil {
		h.last.Input, h.last.Output, h.last.Cached, h.last.CacheKnown = 0, 0, 0, false
	}
	h.fold = fold{}
}

// Tokens describes a single model request. Zero denotes missing metadata.
// A catalog on another client can estimate a window, not confirm it.
type Tokens struct {
	Input, Window   int64
	Cached, Output  int64
	CacheKnown      bool
	EstimatedWindow bool
}

func (h *Harness) LastInput() Tokens { return h.last }

func (t Tokens) String() string {
	input, window, source := "unknown", "unknown", ""
	if t.Input > 0 {
		input = strconv.FormatInt(t.Input, 10)
	}
	if t.Window > 0 {
		window = strconv.FormatInt(t.Window, 10)
		if t.EstimatedWindow {
			window = "~" + window
			source = " (catalog)"
		}
	}
	text := fmt.Sprintf("Context (last input): %s / %s tokens%s", input, window, source)
	if t.Input > 0 && t.CacheKnown {
		text += fmt.Sprintf(" · %d cached · %d uncached", t.Cached, t.Input-t.Cached)
	}
	return text
}

const CompactTool = "compact_context"
const CompactHelp = `Input: N followed by a space and a short replacement note. Fold the oldest N visible exchanges plus any existing note. Keep the latest exchange intact. Preserve important decisions and constraints.`

// Edits are proposals until the surrounding turn finishes successfully.
func (f *fold) compact(history Context, input string) (string, error) {
	text, summary, _ := strings.Cut(strings.TrimSpace(input), " ")
	n, err := strconv.Atoi(text)
	summary = strings.TrimSpace(summary)
	visible := f.view(history)
	if err != nil || n < 1 || n >= len(visible.Context) || summary == "" || !utf8.ValidString(summary) {
		return "", errors.New("invalid context edit: keep the latest exchange and supply a note")
	}
	next := fold{through: f.through + n, note: "Earlier assistant note: " + summary}
	if f.edited != nil {
		next.through = len(history)
		next.edited = slices.Clone(visible.Context[n:])
	}
	before, after := visible.Bytes(), next.view(history).Bytes()
	if after >= before {
		return "", errors.New("context edit must reduce replay text")
	}
	*f = next
	return "Earlier exchanges replaced with an assistant note.", nil
}

// Transcript is the portable data of a completed conversation. It cannot
// install a model, tool, signal or permission when reopened.
type Transcript struct {
	History Context
	Hidden  int
	Edited  Context
	Note    string
	Last    Tokens
}

func (h *Harness) Transcript() Transcript {
	return Transcript{History: h.Context, Hidden: h.fold.through, Edited: h.fold.edited, Note: h.fold.note, Last: h.last}
}

func (h *Harness) Resume(t Transcript) error {
	// A provider switch can checkpoint an explicit working edit between
	// turns, before the next request has appended a new exchange.
	if t.Hidden < 0 || t.Hidden > len(t.History) || t.Hidden > 0 && t.Hidden == len(t.History) && t.Edited == nil || t.Edited == nil && (t.Hidden == 0) != (t.Note == "") || t.Last.Input < 0 || t.Last.Window < 0 {
		return errors.New("invalid saved context")
	}
	if t.Edited != nil && !matchesHistory(t.Edited, t.History[:t.Hidden]) {
		return errors.New("invalid saved edit")
	}
	for _, x := range t.History {
		if strings.TrimSpace(x.Prompt) == "" || strings.TrimSpace(x.Answer) == "" {
			return errors.New("invalid saved exchange")
		}
		for _, result := range x.Results {
			if result.Call.Name == "" || result.Call.ID == "" {
				return errors.New("invalid saved tool observation")
			}
		}
	}
	h.Context, h.fold, h.last = t.History, fold{through: t.Hidden, edited: t.Edited, note: t.Note}, t.Last
	return nil
}
