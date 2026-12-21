// Package board tracks declared work across Actors in one workspace.
// Satisfies: S1.7.3.
package board

import (
	"errors"
	"fmt"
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

// Mark attributes activity to its Process or the local operator (@user).
// GoalRevision is the goal intent a goal-linked record was made under. A
// record keeps it when the goal is later revised; it is never relabelled.
type Mark struct {
	To           string `json:"to,omitempty"` // addressed need; still shared on this Board
	GoalID       string `json:"goal_id,omitempty"`
	GoalRevision int    `json:"goal_revision,omitempty"`
	Parent       string `json:"parent,omitempty"`
	Kind         string `json:"kind"`
	Scope        string `json:"scope"`
	Actor        string `json:"actor"`
	ProcessID    string `json:"process_id,omitempty"`
	NeedID       string `json:"need_id,omitempty"`
	InstanceID   string `json:"instance_id,omitempty"`
	// Runner is the name an earlier build gave InstanceID. Read moves it
	// there, so the board is written back with instance_id alone.
	Runner       string    `json:"runner_id,omitempty"`
	At           time.Time `json:"at"`
	Text         string    `json:"text,omitempty"`
	Submission   string    `json:"submission,omitempty"`   // operator confirmation ID, see SubmitWork
	Registration uint64    `json:"registration,omitempty"` // runtime-supplied, opaque to the board
}

// Notification renders an untrusted board event for a subscriber's inbox.
func (m Mark) Notification() string {
	if m.Kind == "refresh" {
		return "Board changes exceeded the replay window; board shows the current state."
	}
	body := fmt.Sprintf("%s %s %s", m.Kind, m.Scope, m.Actor)
	if m.To != "" {
		body += " → " + m.To
	}
	if m.ProcessID != "" {
		body += " (" + m.ProcessID + ")"
	}
	if m.GoalID != "" {
		body += " #" + m.GoalID
	}
	if m.NeedID != "" {
		body += " #" + m.NeedID
	}
	if m.Text != "" {
		body += " " + m.Text
	}
	return body
}

// View omits replay state and other Actors' watches.
type View struct {
	Goals        []Goal `json:"goals,omitempty"`
	Claims       []Mark `json:"claims"`
	Reservations []Mark `json:"reservations,omitempty"`
	Notes        []Mark `json:"notes"`
	Needs        []Mark `json:"needs,omitempty"`
	Watching     string `json:"watching,omitempty"`
	OwnScope     string `json:"own_scope,omitempty"`
}

// State is private to the registry. Keep observations independently of
// claim traffic so a burst of short runs cannot erase all the findings.
type State struct {
	Goals        []Goal `json:"goals,omitempty"`
	Claims       []Mark `json:"claims"`
	Reservations []Mark `json:"reservations,omitempty"`
	Notes        []Mark `json:"notes"`
	Needs        []Mark `json:"needs,omitempty"`
	Changes      []Mark `json:"changes"`
	Sequence     uint64 `json:"sequence"`
}

// Read checks the on-disk bounds before loading a board under the registry lock.
func Read(path string) (*State, error) {
	s, err := privatejson.Read[State](path, 2<<20)
	if err != nil || len(s.Goals) > maxGoals || len(s.Claims) > maxClaims || len(s.Reservations) > len(s.Claims) || len(s.Notes) > maxNotes || len(s.Needs) > maxNeeds*(1+maxAnswers) ||
		uint64(len(s.Changes)) != min(s.Sequence, maxChanges) {
		return nil, errors.New("board_unavailable")
	}
	renamed := func(marks []Mark) {
		for i := range marks {
			m := &marks[i]
			if m.InstanceID == "" {
				m.InstanceID = m.Runner
			}
			m.Runner = ""
		}
	}
	for _, marks := range [][]Mark{s.Claims, s.Reservations, s.Notes, s.Needs, s.Changes} {
		renamed(marks)
	}
	for i := range s.Goals {
		g := &s.Goals[i]
		if g.InstanceID == "" {
			g.InstanceID = g.Runner
		}
		g.Runner = ""
		renamed(g.Evidence)
		renamed(g.Prior)
		renamed(g.Journal)
		if g.Holder != nil || len(g.Evidence) > maxEvidence || g.GoalID == "" || !ValidScope(g.Scope) || !validText(g.Text) || g.State != "open" && g.State != "parked" && g.State != "done" ||
			!legacyRevision(&g.Mark) || g.GoalRevision != len(g.Prior)+1 || !validPrior(*g) {
			return nil, errors.New("board_unavailable")
		}
		if !validJournal(g) {
			return nil, errors.New("board_unavailable")
		}
		for j := range g.Evidence {
			e := &g.Evidence[j]
			if !legacyRevision(e) || e.GoalID != g.GoalID || e.GoalRevision > g.GoalRevision {
				return nil, errors.New("board_unavailable")
			}
		}
	}
	for _, marks := range [][]Mark{s.Claims, s.Reservations, s.Notes, s.Needs, s.Changes} {
		for i := range marks {
			if !legacyRevision(&marks[i]) {
				return nil, errors.New("board_unavailable")
			}
		}
	}
	if !s.validThreads() {
		return nil, errors.New("board_unavailable")
	}
	return s, nil
}

// legacyRevision reads a goal-linked record written before revisions existed
// as the first intent. It never links a record that had no goal.
func legacyRevision(m *Mark) bool {
	if m.GoalID == "" {
		return m.GoalRevision == 0
	}
	if m.GoalRevision == 0 {
		m.GoalRevision = 1
	}
	return m.GoalRevision > 0 && m.GoalRevision <= maxPrior+1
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
	// Only take links a claim to a goal.
	m.GoalID, m.GoalRevision = "", 0
	s.Claims = append(s.Claims, m)
	return nil
}

func (s *State) record(m Mark) {
	s.Sequence++
	s.Changes = append(s.Changes, m)
	s.Changes = s.Changes[max(0, len(s.Changes)-maxChanges):]
	if m.Kind == "finding" || m.Kind == "trail" || m.Kind == "resolved" {
		s.remember(m)
	}
}

func (s *State) remember(m Mark) {
	s.Notes = append(s.Notes, m)
	s.Notes = s.Notes[max(0, len(s.Notes)-maxNotes):]
}

// Reconcile publishes committed starts and retires ended Processes once,
// including leases recovered after a crash. Never copy a provider error.
func (s *State) Reconcile(status func(string) (string, time.Time)) bool {
	changed := false
	live := s.Claims[:0]
	for _, m := range s.Claims {
		state, ended := status(m.ProcessID)
		if state == "" {
			// A missing registry entry cannot keep a reservation alive.
			if m.Kind == "claim" {
				s.dropGoal(m.ProcessID, time.Now().UTC())
				s.unreserve(m.ProcessID, "", time.Now().UTC())
			}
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
		s.dropGoal(m.ProcessID, ended)
		s.unreserve(m.ProcessID, "", ended)
		m.At, m.Kind = ended, "released"
		if state != "succeeded" {
			m.Kind, m.Text = "trail", state
			s.evidence(m)
		} else {
			s.record(m)
		}
		changed = true
	}
	s.Claims = live
	return changed
}

// Input gives an Actor no way to choose the writer, recipient or workspace.
type Input struct {
	Invite  *Invitation `json:"invite,omitempty"`
	Goal    *Proposal   `json:"goal,omitempty"`
	Take    *string     `json:"take,omitempty"`
	Drop    *string     `json:"drop,omitempty"`
	Finding *string     `json:"finding,omitempty"`
	Need    *string     `json:"need,omitempty"`
	Answer  *Answer     `json:"answer,omitempty"`
	Resolve *string     `json:"resolve,omitempty"`
	Trail   *string     `json:"trail,omitempty"`
	Watch   *string     `json:"watch,omitempty"`
	Focus   *string     `json:"focus,omitempty"`
	Reserve *string     `json:"reserve,omitempty"`
	Release *string     `json:"release,omitempty"`
}

// IsView selects the private watch/snapshot path. Mixed requests must go
// through Publish so a write cannot silently change the subscriber's watch.
func (in Input) IsView() bool {
	return !in.isGoal() && !in.isNeed() && in.Finding == nil && in.Trail == nil && in.Reserve == nil && in.Release == nil
}

// Publish accepts one observation or reservation change on a live claim.
func (s *State) Publish(process string, in Input) (Mark, error) {
	if in.Focus != nil {
		return Mark{}, errors.New("invalid_mark")
	}
	if in.isGoal() {
		return s.changeGoal(process, in)
	}
	if in.isNeed() {
		claim, ok := s.liveClaim(process)
		if !ok {
			return Mark{}, errors.New("claim_required")
		}
		return s.changeNeed(claim, in)
	}
	if in.Reserve != nil || in.Release != nil {
		return s.reserve(process, in)
	}
	if in.Watch != nil || (in.Finding == nil) == (in.Trail == nil) {
		return Mark{}, errors.New("invalid_mark")
	}
	kind, text := "finding", in.Finding
	if in.Trail != nil {
		kind, text = "trail", in.Trail
	}
	if !validText(*text) {
		return Mark{}, errors.New("invalid_mark")
	}
	m, ok := s.liveClaim(process)
	if !ok {
		return Mark{}, errors.New("claim_required")
	}
	// A worker's own evidence fails explicitly when the goal journal is full.
	if g := s.goal(m.GoalID); g != nil && !g.journalRoom(1) {
		return Mark{}, errors.New("journal_full")
	}
	m.Kind, m.Text, m.At = kind, *text, time.Now().UTC()
	return s.evidence(m), nil
}

func validText(text string) bool {
	return len(text) <= 512 && utf8.ValidString(text) && strings.TrimSpace(text) != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func (s *State) liveClaim(process string) (Mark, bool) {
	for _, m := range s.Claims {
		if m.ProcessID == process && m.Kind == "claim" {
			return m, true
		}
	}
	return Mark{}, false
}

func covers(parent, scope string) bool {
	return parent == "." || scope == parent || strings.HasPrefix(scope, parent+"/")
}

// Watch is a private cursor in the subscriber's inbox.
type Watch struct {
	Scope  string `json:"scope"`
	Cursor uint64 `json:"cursor"`
}

// Inspect optionally changes a watch. Start at the current snapshot.
// Retrying the same subscription never skips a backlog.
func (s *State) Inspect(process string, watch *Watch, in Input) (View, error) {
	if !in.IsView() || (in.Focus != nil && in.Watch != nil) {
		return View{}, errors.New("invalid_mark")
	}
	if scope := in.Watch; scope != nil && *scope != watch.Scope {
		if *scope != "" && !ValidScope(*scope) {
			return View{}, errors.New("invalid_scope")
		}
		*watch = Watch{*scope, s.Sequence}
	}
	focus := "."
	if in.Focus != nil {
		focus = *in.Focus
	}
	claim, _ := s.liveClaim(process)
	view := View{
		Goals: s.Goals, Claims: s.Claims, Notes: s.Notes, Reservations: s.Reservations, Needs: s.Needs,
		Watching: watch.Scope, OwnScope: claim.Scope,
	}
	return view.Focus(focus)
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
		if m.Actor != actor && covers(watch.Scope, m.Scope) && !send(m) {
			return
		}
		watch.Cursor = seq
	}
}
