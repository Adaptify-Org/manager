package direct

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"manager/internal/harness"
	"manager/internal/privatejson"
	"manager/internal/project"
)

// Operator-only index, separate from tasks.json (older clients reject new
// fields), provider replay, and the shared Board. Paths are labels, never
// arguments to open. Only an explicit link or reviewed turn can add a row.
type WorkEntry struct {
	ID                        int
	Work                      WorkRef
	Intent                    int
	At                        time.Time
	Directory, Scope, Session string
	Branch, Path, Code        string       `json:",omitempty"`
	Turn                      int          `json:",omitempty"`
	Attempt                   string       `json:",omitempty"` // empty for an explicit link
	Results                   []WorkResult `json:",omitempty"`
	Omitted                   int          `json:",omitempty"`
}

// Zero At for imported history means time unknown. Store no script, output,
// description, prompt, or answer. A shell exit is not verification.
type WorkResult struct {
	At           time.Time `json:",omitzero"`
	Step         int
	Tool, Status string
	Exit         int `json:",omitempty"`
}

const workResultsLimit = 64

// A label for simple invocations only. The status is always the shell's.
func WorkTool(input string) string {
	s := strings.TrimSpace(input)
	if !strings.ContainsAny(s, "\n\r;&|`$()<>") {
		for _, name := range []string{"go test", "go vet", "pytest", "python3 -m pytest", "python3 -m unittest", "npm test", "cargo test", "make test"} {
			if s == name || strings.HasPrefix(s, name+" ") {
				return name
			}
		}
	}
	return "shell"
}

func (e *WorkEntry) Observe(step int, tool string, at time.Time, u Update) {
	r := WorkResult{At: at, Step: step, Tool: tool, Status: "unknown"}
	switch {
	case u.TimedOut:
		r.Status = "timeout"
	case u.ShellExit != nil && *u.ShellExit == -1:
		r.Status = "signal"
	case u.ShellExit != nil && *u.ShellExit >= 0 && *u.ShellExit <= 255:
		r.Status, r.Exit = "exit", *u.ShellExit
	}
	if len(e.Results) == workResultsLimit {
		e.Results = e.Results[1:]
		e.Omitted++
	}
	e.Results = append(e.Results, r)
}

// Only this chat's already loaded history, between turns. Manager supplied
// the wrapper status; never interpret subsequent lines as process events.
func PreviousResults(x harness.Exchange) WorkEntry {
	var e WorkEntry
	for i, r := range x.Results {
		if r.Call.Name == "shell" {
			e.Observe(i+1, WorkTool(r.Call.Input), time.Time{}, toolCompletion("shell", r.Output))
		}
	}
	return e
}

type WorkLog struct {
	Revision, NextID int
	Entries          []WorkEntry
}

// All personal modes use the same operator index. The opaque session scope
// only gates the existing, provider-bound switch. Never resolve a directory
// or read another transcript from a persisted record.
type WorkStore struct {
	dir, scope string
	memory     WorkLog
}

func (chat *Chat) WorkStore() *WorkStore {
	if chat.c == nil || chat.c.session == nil || chat.Owned() {
		return nil
	}
	base := filepath.Dir(chat.c.session.dir)
	cwd, err := launchDirectory()
	if err != nil || !personalScope(filepath.Base(base), cwd) {
		return nil
	}
	return &WorkStore{dir: filepath.Dir(base), scope: filepath.Base(base)}
}
func (s *WorkStore) Scope() string { return s.scope }

func (e WorkEntry) valid() bool {
	if !e.Work.Valid() || e.Intent <= 0 || e.At.IsZero() || !sessionID.MatchString(e.Session) || !workSpace.MatchString(e.Scope) {
		return false
	}
	if !filepath.IsAbs(e.Directory) || filepath.Clean(e.Directory) != e.Directory || len(e.Directory) > 4096 || len(e.Branch) > 4096 || len(e.Path) > 4096 {
		return false
	}
	for _, s := range []string{e.Directory, e.Path, e.Branch} {
		if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
			return false
		}
	}
	if e.Path != "" {
		return e.Turn == 0 && e.Attempt == "" && len(e.Results) == 0 && e.Omitted == 0 && filepath.IsLocal(e.Path) && filepath.Clean(e.Path) == e.Path && e.Path != "." && (e.Code == "" || len(e.Code) == 2 && strings.Trim(e.Code, "MADRCUT.?") == "")
	}
	if e.Code != "" || len(e.Results) > workResultsLimit || e.Omitted < 0 {
		return false
	}
	switch e.Attempt {
	case "": // A chat bookmark, or an explicit link to an earlier turn.
		if e.Turn < 0 || e.Turn == 0 && (len(e.Results) > 0 || e.Omitted != 0) {
			return false
		}
	case "returned":
		if e.Turn <= 0 {
			return false
		}
	case "started", "interrupted", "failed":
		if e.Turn != 0 {
			return false
		}
	default:
		return false
	}
	prev := 0
	for _, r := range e.Results {
		if r.Step <= prev || WorkTool(r.Tool) != r.Tool || r.Exit < 0 || r.Exit > 255 || (r.Status != "exit" && (r.Exit != 0 || r.Status != "timeout" && r.Status != "unknown" && r.Status != "signal")) {
			return false
		}
		prev = r.Step
	}
	return true
}

func (l WorkLog) valid() bool {
	prev := 0
	for _, e := range l.Entries {
		if e.ID <= prev || !e.valid() {
			return false
		}
		prev = e.ID
	}
	return l.NextID >= prev && l.Revision >= l.NextID
}

func (s *WorkStore) Load() (WorkLog, error) {
	if s.dir == "" {
		l := s.memory
		l.Entries = slices.Clone(l.Entries)
		for i := range l.Entries {
			l.Entries[i].Results = slices.Clone(l.Entries[i].Results)
		}
		return l, nil
	}
	if err := project.CheckHome(s.dir); err != nil {
		return WorkLog{}, err
	}
	l, err := privatejson.Read[WorkLog](filepath.Join(s.dir, "work-links.json"), boardLimit)
	if err != nil || !l.valid() {
		return WorkLog{}, errors.New("private work links unavailable")
	}
	return *l, nil
}

var errLinkChanged = errors.New("link changed · reopen to refresh")

// Reload under the lock: unrelated windows can append while an attempt is
// running. Finish updates only its original row, never recreates a removal.
func (s *WorkStore) update(edit func(*WorkLog) error) (WorkLog, error) {
	if s.dir != "" {
		if err := project.CheckHome(s.dir); err != nil {
			return WorkLog{}, err
		}
		lock, err := os.OpenFile(filepath.Join(s.dir, "work-links.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
		if err != nil {
			return WorkLog{}, err
		}
		defer lock.Close()
		if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return WorkLog{}, errors.New("private links busy · retry")
		}
	}
	l, err := s.Load()
	if err != nil {
		return WorkLog{}, err
	}
	if err = edit(&l); err != nil {
		return WorkLog{}, err
	}
	l.Revision++
	if !l.valid() {
		return WorkLog{}, errors.New("invalid private work link")
	}
	data, err := json.Marshal(l)
	if err != nil || len(data) > boardLimit {
		return WorkLog{}, errors.New("private links full · remove old links")
	}
	if s.dir == "" {
		s.memory = l
		return s.Load()
	}
	if err = writeState(s.dir, "work-links.json", data); err != nil {
		return WorkLog{}, err
	}
	return l, nil
}

func (s *WorkStore) Add(e WorkEntry) (WorkLog, error) {
	return s.update(func(l *WorkLog) error {
		if e.ID != 0 || e.Scope != s.scope || e.Attempt != "" && e.Attempt != "started" {
			return errLinkChanged
		}
		for _, old := range l.Entries {
			if old.Work != e.Work || old.Intent != e.Intent || old.Directory != e.Directory {
				continue
			}
			sameFile := e.Path != "" && e.Path == old.Path
			sameTurn := e.Path == "" && old.Path == "" && e.Attempt == "" && old.Session == e.Session && old.Turn == e.Turn && (e.Turn > 0 || old.Attempt == "")
			if sameFile || sameTurn {
				return errors.New("already linked on this revision")
			}
		}
		l.NextID++
		e.ID = l.NextID
		e.Results = slices.Clone(e.Results)
		l.Entries = append(l.Entries, e)
		return nil
	})
}

func (s *WorkStore) Remove(e WorkEntry, revision int) (WorkLog, error) {
	return s.update(func(l *WorkLog) error {
		if revision != l.Revision {
			return errLinkChanged
		}
		for i, old := range l.Entries {
			if old.ID == e.ID && old.Work == e.Work && old.Intent == e.Intent {
				l.Entries = slices.Delete(l.Entries, i, i+1)
				return nil
			}
		}
		return errLinkChanged
	})
}

func (s *WorkStore) Finish(e WorkEntry) (WorkLog, error) {
	return s.update(func(l *WorkLog) error {
		for i, old := range l.Entries {
			if old.ID == e.ID && old.Attempt == "started" && e.Attempt != "" && e.Attempt != "started" && old.Work == e.Work && old.Intent == e.Intent && old.Scope == s.scope && old.Session == e.Session {
				old.Attempt, old.Turn, old.Results, old.Omitted = e.Attempt, e.Turn, slices.Clone(e.Results), e.Omitted
				l.Entries[i] = old
				return nil
			}
		}
		return errLinkChanged
	})
}

// RecentChats lists IDs and modification times in this exact launch and
// provider scope. Unlike /sessions it never opens a saved transcript.
type RecentChat struct {
	ID      string
	Updated time.Time
}

func (s *WorkStore) RecentChats() ([]RecentChat, error) {
	if s.dir == "" {
		return nil, nil
	}
	base := filepath.Join(s.dir, s.scope)
	if project.CheckHome(base) != nil {
		return nil, errors.New("private sessions unavailable")
	}
	rows, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	var list []RecentChat
	for _, row := range rows {
		id := row.Name()
		if !row.IsDir() || !sessionID.MatchString(id) {
			continue
		}
		path := filepath.Join(base, id)
		if project.CheckHome(path) != nil {
			continue
		}
		info, err := os.Lstat(filepath.Join(path, "session.json"))
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) {
			list = append(list, RecentChat{id, info.ModTime()})
		}
	}
	slices.SortStableFunc(list, func(a, b RecentChat) int { return b.Updated.Compare(a.Updated) })
	return list[:min(len(list), 64)], nil
}
