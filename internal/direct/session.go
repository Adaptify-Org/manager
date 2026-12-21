package direct

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"manager/internal/harness"
	"manager/internal/privatejson"
	"manager/internal/project"
)

// A private directory per launch location and explicit workspace grant.
// A transcript can never select a path or supply provider credentials.
type session struct {
	onCheckpoint func(*session) error
	committed    bool
	saveFailed   bool
	dir, id      string
	lock         *os.File
	presence     *os.File
	saved        savedSession
	usage        sessionUsage
}
type savedSession struct {
	ID, Model, Binding string
	Transcript         harness.Transcript
	Engine             *engineState `json:",omitempty"`
}

const sessionLimit = 64 << 20

var sessionID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func harnessDir(name string) (string, error) {
	home := os.Getenv("MANAGER_HOME")
	if home == "" {
		base, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(base, ".manager")
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("MANAGER_HOME must be absolute")
	}
	root := filepath.Join(home, "harness", name)
	for _, path := range []string{home, filepath.Dir(root), root} {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if err := project.CheckHome(path); err != nil {
			return "", err
		}
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	return root, nil
}

func launchDirectory() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(cwd)
}

func sessionScope(cwd, repo, branch string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(cwd+"\x00"+repo+"\x00"+branch)))
}

func stateDir(repo, branch string) (string, error) {
	cwd, err := launchDirectory()
	if err != nil {
		return "", err
	}
	return harnessDir(sessionScope(cwd, repo, branch))
}

var errNoSavedSession = errors.New("no saved harness session here; use the same directory and workspace flags")

func openSession(repo, branch, resume string, latest bool) (*session, error) {
	root, err := stateDir(repo, branch)
	if err != nil {
		return nil, err
	}
	return openSessionIn(root, resume, latest)
}

// root is a private harnessDir selected by the caller, never by a transcript.
func openSessionIn(root, resume string, latest bool) (*session, error) {
	var id string
	if latest || resume != "" {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		var newest time.Time
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || !sessionID.MatchString(name) || !strings.HasPrefix(name, resume) {
				continue
			}
			info, err := os.Lstat(filepath.Join(root, name, "session.json"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !latest && id != "" {
				return nil, errors.New("ambiguous session prefix")
			}
			if id == "" || info.ModTime().After(newest) {
				id, newest = name, info.ModTime()
			}
		}
		if id == "" {
			return nil, errNoSavedSession
		}
	} else {
		var nonce [8]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, err
		}
		id = fmt.Sprintf("%x", nonce)
		if err := os.Mkdir(filepath.Join(root, id), 0700); err != nil {
			return nil, err
		}
	}
	s := &session{dir: filepath.Join(root, id), id: id}
	if err := project.CheckHome(s.dir); err != nil {
		return nil, err
	}
	var err error
	s.lock, err = os.OpenFile(filepath.Join(s.dir, "lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(s.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		s.lock.Close()
		return nil, errors.New("session already open")
	}
	if latest || resume != "" {
		record, err := privatejson.Read[savedSession](filepath.Join(s.dir, "session.json"), sessionLimit)
		if err != nil || record.ID != id || record.Model == "" || record.Binding == "" || record.Engine != nil && len(record.Engine.Desk) > deskLimit {
			s.lock.Close()
			return nil, errors.New("invalid or unsafe harness session")
		}
		s.saved = *record
		s.committed = true
	}
	return s, nil
}

func (s *session) binding(base, key, model string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.dir+"\x00"+base+"\x00"+key+"\x00"+model)))
}

// Bind the session to the same endpoint, credential, model and scope. No
// credential, URL or model from a transcript is used to configure a request.
func (s *session) bind(h *harness.Harness, base, key, model string) error {
	binding := s.binding(base, key, model)
	if s.saved.ID != "" {
		if s.saved.Binding != binding || s.saved.Model != model {
			return errors.New("session provider, key or model changed; select the original connection or start a new session")
		}
		if err := h.Resume(s.saved.Transcript); err != nil {
			return err
		}
		s.loadUsage(accountLabel(base, key))
	} else {
		s.usage.Account = accountLabel(base, key)
		s.saved = savedSession{ID: s.id, Binding: binding, Model: model}
	}
	s.showPresence()
	return nil
}

func (s *session) save(h *harness.Harness) error {
	if s == nil {
		return nil
	}
	s.saveFailed = true
	s.saved.Transcript = h.Transcript()
	b, err := json.Marshal(s.saved)
	if err != nil {
		return err
	}
	if len(b) > sessionLimit {
		return errors.New("session exceeds private storage limit; previous save preserved")
	}
	if err := writeState(s.dir, "session.json", b); err != nil {
		return err
	}
	// Usage is a disposable local index, never a condition for saving a chat.
	s.saveUsage()
	s.committed = true
	if s.onCheckpoint != nil {
		if err := s.onCheckpoint(s); err != nil {
			return err
		}
	}
	s.saveFailed = false
	return nil
}

func writeState(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, ".saving-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func (s *session) close() {
	defer s.lock.Close()
	s.clearPresence()
	if _, err := os.Lstat(filepath.Join(s.dir, "session.json")); os.IsNotExist(err) {
		os.RemoveAll(s.dir)
	}
}
