// Package board tracks declared work across Actors in one workspace.
// Satisfies: S1.7.3.
package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"manager/internal/privatejson"
)

// Every board call returns the live claims and notes whole into the
// model's context. The board holds at most maxClaims live claims, and a
// further claim is refused with board_full; the last maxNotes notes, older
// ones leaving as new ones come; and the last maxChanges changes, which a
// watcher reads by sequence, so a gap shows as a refresh. A note is one
// line of up to 512 bytes, so a full view stays under 64 KiB.
const (
	maxClaims  = 128
	maxNotes   = 32
	maxChanges = 128
)

var scopeChars = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)

// ValidScope accepts a relative label or "." for the whole board.
// Scopes have path boundaries but never resolve to files.
// A scope is a label like a short path; 128 bytes holds any real one.
func ValidScope(scope string) bool {
	return len(scope) <= 128 && fs.ValidPath(scope) && scopeChars.MatchString(scope)
}

// Mark attributes a claim or observation to the Process that made it.
// Only the note text comes from the model.
type Mark struct {
	Kind       string    `json:"kind"`
	Scope      string    `json:"scope"`
	Actor      string    `json:"actor"`
	ProcessID  string    `json:"process_id"`
	InstanceID string    `json:"instance_id,omitempty"`
	At         time.Time `json:"at"`
	Text       string    `json:"text,omitempty"`
}

// UnmarshalJSON reads a Mark as strictly as the rest of a board file. A
// board an earlier build wrote names the instance ID runner_id, so that
// name reads as instance_id too; the board is written back with
// instance_id.
func (m *Mark) UnmarshalJSON(data []byte) error {
	type stored Mark
	var v struct {
		stored
		Old string `json:"runner_id"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*m = Mark(v.stored)
	if m.InstanceID == "" {
		m.InstanceID = v.Old
	}
	return nil
}

// View omits replay state and other Actors' watches.
type View struct {
	Claims   []Mark `json:"claims"`
	Notes    []Mark `json:"notes"`
	Watching string `json:"watching,omitempty"`
	OwnScope string `json:"own_scope,omitempty"`
}

// State is private to the registry. Keep observations independently of
// claim traffic so a burst of short runs cannot erase all the findings.
type State struct {
	Claims   []Mark `json:"claims"`
	Notes    []Mark `json:"notes"`
	Changes  []Mark `json:"changes"`
	Sequence uint64 `json:"sequence"`
}

// Read checks the on-disk bounds before loading a board under the registry lock.
func Read(path string) (*State, error) {
	s, err := privatejson.Read[State](path, 1<<20)
	if err != nil || len(s.Claims) > maxClaims || len(s.Notes) > maxNotes ||
		uint64(len(s.Changes)) != min(s.Sequence, maxChanges) {
		return nil, errors.New("board_unavailable")
	}
	return s, nil
}

// Start reserves an advisory claim. A missing registry commit discards it
// without emitting an event. Overlapping scopes still allow parallel work.
func (s *State) Start(m Mark) error {
	if !ValidScope(m.Scope) || m.ProcessID == "" || m.Actor == "" {
		return errors.New("invalid_scope")
	}
	if len(s.Claims) >= maxClaims {
		return errors.New("board_full")
	}
	s.Claims = append(s.Claims, m)
	return nil
}

func (s *State) record(m Mark) {
	s.Sequence++
	s.Changes = append(s.Changes, m)
	s.Changes = s.Changes[max(0, len(s.Changes)-maxChanges):]
	if m.Kind == "finding" || m.Kind == "trail" {
		s.Notes = append(s.Notes, m)
		s.Notes = s.Notes[max(0, len(s.Notes)-maxNotes):]
	}
}

// Reconcile publishes committed starts and retires ended Processes once,
// including leases recovered after a crash. Never copy a provider error.
func (s *State) Reconcile(status func(string) (string, time.Time)) bool {
	changed := false
	live := s.Claims[:0]
	for _, m := range s.Claims {
		state, ended := status(m.ProcessID)
		if state == "" {
			changed = true
			continue
		}
		if m.Kind == "" {
			m.Kind = "claim"
			s.record(m)
			changed = true
		}
		if state == "running" {
			live = append(live, m)
			continue
		}
		m.At, m.Kind = ended, "released"
		if state != "succeeded" {
			m.Kind, m.Text = "trail", state
		}
		s.record(m)
		changed = true
	}
	s.Claims = live
	return changed
}

// Input gives an Actor no way to choose the writer, recipient or workspace.
type Input struct {
	Finding *string `json:"finding,omitempty"`
	Trail   *string `json:"trail,omitempty"`
	Watch   *string `json:"watch,omitempty"`
}

// Publish accepts a single short observation on the caller's live claim.
func (s *State) Publish(process string, in Input) (Mark, error) {
	if in.Watch != nil || (in.Finding == nil) == (in.Trail == nil) {
		return Mark{}, errors.New("invalid_mark")
	}
	kind, text := "finding", in.Finding
	if in.Trail != nil {
		kind, text = "trail", in.Trail
	}
	if len(*text) > 512 || !utf8.ValidString(*text) || strings.TrimSpace(*text) == "" ||
		strings.IndexFunc(*text, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return Mark{}, errors.New("invalid_mark")
	}
	for _, m := range s.Claims {
		if m.ProcessID == process && m.Kind == "claim" {
			m.Kind, m.Text, m.At = kind, *text, time.Now().UTC()
			s.record(m)
			return m, nil
		}
	}
	return Mark{}, errors.New("claim_required")
}

// Watch is a private cursor in the subscriber's inbox.
type Watch struct {
	Scope  string `json:"scope"`
	Cursor uint64 `json:"cursor"`
}

// Inspect optionally changes a watch. Start at the current snapshot.
// Retrying the same subscription never skips a backlog.
func (s *State) Inspect(process string, watch *Watch, scope *string) (View, error) {
	if scope != nil && *scope != watch.Scope {
		if *scope != "" && !ValidScope(*scope) {
			return View{}, errors.New("invalid_scope")
		}
		*watch = Watch{*scope, s.Sequence}
	}
	out := View{Claims: append([]Mark{}, s.Claims...), Notes: append([]Mark{}, s.Notes...), Watching: watch.Scope}
	for _, m := range s.Claims {
		if m.ProcessID == process {
			out.OwnScope = m.Scope
		}
	}
	return out, nil
}

// Replay advances only past accepted messages. If a reader has fallen
// behind the replay window, signal the gap before replaying newer updates.
func (s *State) Replay(actor string, watch *Watch, send func(Mark) bool) {
	if watch.Scope == "" {
		return
	}
	base := s.Sequence - uint64(len(s.Changes))
	if watch.Cursor < base {
		if !send(Mark{Kind: "refresh", At: s.Changes[0].At}) {
			return
		}
		watch.Cursor = base
	}
	for i, m := range s.Changes {
		seq := base + uint64(i) + 1
		if seq <= watch.Cursor {
			continue
		}
		if m.Actor != actor && (watch.Scope == "." || m.Scope == watch.Scope || strings.HasPrefix(m.Scope, watch.Scope+"/")) && !send(m) {
			return
		}
		watch.Cursor = seq
	}
}
