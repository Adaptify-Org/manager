// The personal task board is local operator state, never part of a transcript,
// the shared Actor board, or the worker's pending messages.
package direct

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"manager/internal/privatejson"
	"manager/internal/project"
)

const (
	Idea       = "Idea"
	Focus      = "Focus"
	Parked     = "Parked"
	Sent       = "Sent"
	Done       = "Done"
	TaskLimit  = 16 << 10
	boardLimit = 4 << 20
)

// WorkRef is a private bookmark, never a capability. A persisted link must
// match the active registration, Board and reader before resolving the ID.
// Value fields preserve card comparison and snapshot ownership.
type WorkRef struct {
	Team, Actor, Project, Workspace, Goal string
	Registration                          uint64
}

var (
	workTeam    = regexp.MustCompile(`^(legacy|p-[0-9a-f]{16})$`)
	workActor   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)
	workProject = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	workSpace   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	workGoal    = regexp.MustCompile(`^[A-Z2-7]{12}$`)
)

func (r WorkRef) Valid() bool {
	return r.Registration > 0 && workTeam.MatchString(r.Team) && workActor.MatchString(r.Actor) && workProject.MatchString(r.Project) && workSpace.MatchString(r.Workspace) && workGoal.MatchString(r.Goal)
}

type TaskCard struct {
	Work        WorkRef `json:"work,omitzero"`
	Turn        int     `json:"turn,omitempty"`
	ID          int
	Text, State string
	Session     string `json:",omitempty"` // a bookmark, not part of the task text
	Handoff     string `json:",omitempty"`
}

type TaskBoard struct {
	Revision, NextID int
	Cards            []TaskCard
}

// Snapshot the location between turns. Even while Submit owns the conversation,
// the UI can safely use this independent handle. Ephemeral chats never write.
type TaskStore struct {
	dir    string
	memory TaskBoard
}

func (chat *Chat) TaskStore() *TaskStore {
	s := &TaskStore{}
	if chat.c != nil && chat.c.session != nil {
		s.dir = filepath.Dir(chat.c.session.dir)
	}
	return s
}

func (b TaskBoard) Card(id int) *TaskCard {
	for i := range b.Cards {
		if b.Cards[i].ID == id {
			return &b.Cards[i]
		}
	}
	return nil
}

func (b TaskBoard) Focused() *TaskCard {
	for i := range b.Cards {
		if b.Cards[i].State == Focus {
			return &b.Cards[i]
		}
	}
	return nil
}

func validText(text string) bool {
	return len(text) <= TaskLimit && strings.TrimSpace(text) != "" && utf8.ValidString(text) && strings.IndexFunc(text, func(r rune) bool {
		return r != '\n' && r != '\t' && !unicode.IsPrint(r)
	}) == -1
}

func (b TaskBoard) valid() bool {
	focused, prev := false, 0
	for _, c := range b.Cards {
		if c.Work != (WorkRef{}) && !c.Work.Valid() {
			return false
		}
		if c.Turn < 0 || c.Turn > 0 && c.Session == "" || c.ID <= prev || c.ID > b.NextID || !validText(c.Text) || c.Session != "" && !sessionID.MatchString(c.Session) || c.Handoff != "" && !validText(c.Handoff) {
			return false
		}
		prev = c.ID
		switch c.State {
		case Focus:
			if focused {
				return false
			}
			focused = true
		case Idea, Parked, Sent, Done:
		default:
			return false
		}
	}
	return b.NextID >= 0 && b.Revision >= b.NextID
}

func (s *TaskStore) Load() (TaskBoard, error) {
	if s.dir == "" {
		b := s.memory
		b.Cards = append([]TaskCard(nil), b.Cards...)
		return b, nil
	}
	if err := project.CheckHome(s.dir); err != nil {
		return TaskBoard{}, err
	}
	b, err := privatejson.Read[TaskBoard](filepath.Join(s.dir, "tasks.json"), boardLimit)
	if err != nil || !b.valid() {
		return TaskBoard{}, errors.New("invalid or unsafe task board")
	}
	return *b, nil
}

// Multiple terminals may share this scope. Never replace a newer snapshot
// with a stale edit. In particular a failed write cannot change local focus.
func (s *TaskStore) Update(revision int, edit func(*TaskBoard) error) (TaskBoard, error) {
	if s.dir != "" {
		if err := project.CheckHome(s.dir); err != nil {
			return TaskBoard{}, err
		}
		lock, err := os.OpenFile(filepath.Join(s.dir, "tasks.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
		if err != nil {
			return TaskBoard{}, err
		}
		defer lock.Close()
		if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return TaskBoard{}, errors.New("board busy · retry")
		}
	}
	b, err := s.Load()
	if err != nil {
		return TaskBoard{}, err
	}
	if b.Revision != revision {
		return TaskBoard{}, errors.New("board changed · reopen to refresh")
	}
	if err := edit(&b); err != nil {
		return TaskBoard{}, err
	}
	b.Revision++
	if !b.valid() {
		return TaskBoard{}, errors.New("invalid task · use plain text up to 16 KiB")
	}
	data, err := json.Marshal(b)
	if err != nil || len(data) > boardLimit {
		return TaskBoard{}, errors.New("board full · remove old cards")
	}
	if s.dir == "" {
		s.memory = b
		s.memory.Cards = append([]TaskCard(nil), b.Cards...)
	} else if err := writeState(s.dir, "tasks.json", data); err != nil {
		return TaskBoard{}, err
	}
	return b, nil
}
