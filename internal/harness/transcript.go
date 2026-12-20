// Adapted from GoHand internal/loop/agent.go (saveTranscript, itemsOf and
// loadTranscriptIfEdited), 133fd0c, MIT. See packaging/THIRD_PARTY_NOTICES.
package harness

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Only the working projection crosses the sandbox boundary. The canonical
// transcript, credential binding and current turn never come from this file.
type workingItems struct {
	Items []Exchange `json:"items"`
	Note  string     `json:"note"`
}

type transcriptFile struct {
	path          string
	transcriptSha [32]byte
}

const editLimit = 64 << 20

func saveTranscript(dir string, v View) (transcriptFile, error) {
	items := v.Context
	if items == nil {
		items = Context{}
	}
	raw, err := json.Marshal(workingItems{items, v.Note})
	if err != nil {
		return transcriptFile{}, err
	}
	return writeProjection(dir, raw)
}

func writeProjection(dir string, raw []byte) (transcriptFile, error) {
	file := transcriptFile{path: filepath.Join(dir, "transcript.json")}
	if len(raw) > editLimit {
		return file, errors.New("working transcript too large")
	}
	file.transcriptSha = sha256.Sum256(raw)
	// The previous filename is controlled by a tool. Never open it for writing.
	tmp, err := os.CreateTemp(dir, ".transcript-")
	if err != nil {
		return file, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return file, err
	}
	return file, os.Rename(tmp.Name(), file.path)
}

// Accept a list or {"items": [...]}, like GoHand. Allow removing or moving
// complete exchanges and dropping observations, not fabricating user text,
// command output or grants. New prose is always an assistant note.
func itemsOf(raw []byte, old View) (workingItems, error) {
	invalid := errors.New("expected existing exchanges and an optional assistant note")
	var data workingItems
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || !utf8.Valid(raw) {
		return data, invalid
	}
	if raw[0] == '[' {
		raw = append(append([]byte(`{"items":`), raw...), '}')
		data.Note = old.Note
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&data) != nil || dec.Decode(new(any)) != io.EOF || data.Items == nil || len(data.Items) > len(old.Context) {
		return data, invalid
	}
	if !matchesHistory(data.Items, old.Context) {
		return data, invalid
	}
	return data, nil
}

func (f transcriptFile) loadTranscriptIfEdited(pending *fold, history Context) string {
	rejected := "\n[harness] transcript.json edit rejected; keeping the previous view."
	raw, err := f.edits()
	if err != nil {
		return rejected
	}
	if raw == nil {
		return ""
	}
	old := pending.view(history)
	items, err := itemsOf(raw, old)
	if err != nil {
		return rejected + " " + err.Error()
	}
	// The current prompt and tool results are appended separately by Turn.
	*pending = fold{through: len(history), edited: items.Items, note: items.Note}
	return fmt.Sprintf("\n[harness] loaded your edited transcript.json (%d -> %d exchanges).", len(old.Context), len(items.Items))
}

// A stub marks a removed observation without imitating command output.
func trimmed(stub, original string) bool {
	return strings.HasPrefix(stub, "[trimmed]") && len(stub) <= 240 && len(stub) < len(original) && !strings.ContainsAny(stub, "\n\x00")
}

func matchesHistory(items, history Context) bool {
	type pair struct{ prompt, answer string }
	available := make(map[pair][]Exchange, len(history))
	for _, x := range history {
		k := pair{x.Prompt, x.Answer}
		available[k] = append(available[k], x)
	}
	for _, item := range items {
		k := pair{item.Prompt, item.Answer}
		matches := available[k]
		i := slices.IndexFunc(matches, func(x Exchange) bool {
			if x.BoardEvent != item.BoardEvent {
				return false
			}
			rest := x.Results
			for _, result := range item.Results {
				j := slices.IndexFunc(rest, func(r Result) bool {
					return r.Call == result.Call && (r.Output == result.Output || trimmed(result.Output, r.Output))
				})
				if j < 0 {
					return false
				}
				rest = rest[j+1:]
			}
			return true
		})
		if i < 0 {
			return false
		}
		matches[i] = matches[len(matches)-1]
		available[k] = matches[:len(matches)-1]
	}
	return true
}

func (f transcriptFile) edits() ([]byte, error) {
	file, err := os.OpenFile(f.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("invalid working transcript")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > editLimit || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New("invalid working transcript")
	}
	raw, err := io.ReadAll(io.LimitReader(file, editLimit+1))
	if err != nil || len(raw) > editLimit {
		return nil, errors.New("invalid working transcript")
	}
	if sha256.Sum256(raw) == f.transcriptSha {
		return nil, nil
	}
	return raw, nil
}

// WithProjection shares one working file, never the runtime state directory.
// A tool can propose data, not a path or a shell grant.
func WithProjection(dir, raw string, run func() (string, error)) (string, string, error) {
	file, err := writeProjection(dir, []byte(raw))
	if err != nil {
		return "", "", err
	}
	defer os.Remove(file.path)
	note := transcriptFile{path: filepath.Join(dir, "context.txt"), transcriptSha: sha256.Sum256(nil)}
	f, err := os.OpenFile(note.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", "", err
	}
	defer os.Remove(note.path)
	if err := f.Close(); err != nil {
		return "", "", err
	}
	output, err := run()
	if err != nil {
		return "", "", err
	}
	edit, err := file.edits()
	if err != nil {
		return output + "\n[harness] unsafe transcript edit rejected", "", nil
	}
	text, err := note.edits()
	if err != nil || len(text) > 0 && (len(edit) > 0 || !utf8.Valid(text) || len(bytes.TrimSpace(text)) == 0 || len(text) > 65536) {
		return output + "\n[harness] edit rejected: use one working file; notes must be nonempty UTF-8 up to 64 KiB", "", nil
	}
	if len(text) > 0 {
		edit, _ = json.Marshal(map[string]any{"items": []any{}, "note": string(text)})
	}
	return output, string(edit), nil
}

// EditView validates a staged next-turn replay against the previously visible
// exchanges, never the whole archive. A projection cannot revive hidden or
// independent Board messages, add user text, or change historical actions.
func EditView(dir string, view *View, run func() (string, error)) (string, bool, error) {
	items := view.Context
	if items == nil {
		items = Context{}
	}
	raw, err := json.Marshal(workingItems{items, view.Note})
	if err != nil {
		return "", false, err
	}
	out, edit, err := WithProjection(dir, string(raw), run)
	if err != nil || edit == "" {
		return out, false, err
	}
	if !strings.HasPrefix(out, "exit=0\n") {
		return out + "\n[harness] Failed command; replay edit ignored.", false, nil
	}
	next, err := itemsOf([]byte(edit), *view)
	// A native replay imported between providers can be larger than the
	// prose limit. Retaining it byte-for-byte is not authoring a new note.
	if err != nil || next.Note != view.Note && (len(next.Note) > 65536 || strings.ContainsRune(next.Note, 0)) {
		return out + "\n[harness] Replay edit rejected. Keep original exchanges; omit results or stub an Output with one line starting [trimmed]. Prose belongs in the Desk.", false, nil
	}
	view.Context, view.Note = next.Items, next.Note
	return out + "\n[harness] Replay staged for the next turn. This exchange will be appended.", true, nil
}
