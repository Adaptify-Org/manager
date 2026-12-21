// Satisfies: S2.7.6.
package direct

import (
	"cmp"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"manager/internal/project"
)

// SessionPresence is for the local human only. Directory is a display label,
// never a root to open, a permission grant, or an association with a goal.
type SessionPresence struct {
	ID, Directory     string
	TurnKnown, InTurn bool
}

const presenceName = "presence"

// Match a launch location against the existing scope without inspecting a
// saved conversation. Never describe a private copy or Actor as personal work.
func personalScope(scope, dir string) bool {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !utf8.ValidString(dir) || strings.ContainsRune(dir, 0) {
		return false
	}
	for _, protocol := range []string{"openai-chat", "openai-responses", "anthropic", "chatgpt", claudeProtocol} {
		for _, shell := range []bool{false, true} {
			if sessionScope(dir, (options{protocol: protocol, shell: shell}).scope(), "") == scope {
				return true
			}
		}
	}
	return false
}

// A disposable owner-only marker, held exclusively until close. A crashed
// process may leave bytes behind, but even an older client resuming the same
// session cannot bring that stale turn back to life. Never write into a
// pre-existing file, or change the inode used for session exclusion.
func (s *session) showPresence() {
	if s.lock == nil || s.presence != nil {
		return
	}
	cwd, err := launchDirectory()
	if err != nil || len(cwd) > 4096 || !personalScope(filepath.Base(filepath.Dir(s.dir)), cwd) {
		return
	}
	f, err := os.CreateTemp(s.dir, ".presence-")
	if err != nil {
		return
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		if _, err = f.WriteString("0" + cwd); err == nil && os.Rename(f.Name(), filepath.Join(s.dir, presenceName)) == nil {
			s.presence = f
			return
		}
	}
	f.Close()
	os.Remove(f.Name())
}

// Fail to unknown rather than leave a stuck "in turn" indicator.
func (s *session) markTurn(flag byte) {
	if s == nil || s.presence == nil {
		return
	}
	if _, err := s.presence.WriteAt([]byte{flag}, 0); err != nil {
		s.clearPresence()
	}
}

func (s *session) clearPresence() {
	if s.presence != nil {
		os.Remove(filepath.Join(s.dir, presenceName))
		s.presence.Close()
		s.presence = nil
	}
}

func heldLock(path string) *os.File {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 {
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid == uint32(os.Geteuid()) && st.Nlink == 1 && syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == syscall.EWOULDBLOCK {
			return f
		}
	}
	f.Close()
	return nil
}

// ActiveSessions lists only saved session identifiers. Never open a transcript
// or use a PID as proof that a session still has an owner.
func ActiveSessions() ([]string, error) {
	var ids []string
	err := walkSessions(func(path string) {
		if f := heldLock(filepath.Join(path, "lock")); f != nil {
			f.Close()
			ids = append(ids, filepath.Base(path))
		}
	})
	slices.Sort(ids)
	return ids, err
}

// OpenChats is the private Board's richer version of ActiveSessions. A folder
// or turn can be unknown; only the held session lock determines membership.
func OpenChats() ([]SessionPresence, error) {
	var rows []SessionPresence
	cwd, _ := launchDirectory()
	legacy := make(map[string]int)
	err := walkSessions(func(path string) {
		lock := filepath.Join(path, "lock")
		f := heldLock(lock)
		if f == nil {
			return
		}
		defer f.Close()
		scope := filepath.Base(filepath.Dir(path))
		r := SessionPresence{ID: filepath.Base(path)}
		if p := heldLock(filepath.Join(path, presenceName)); p != nil {
			data, err := io.ReadAll(io.LimitReader(p, 4098))
			p.Close()
			if err == nil && len(data) > 1 && len(data) <= 4097 && (data[0] == '0' || data[0] == '1') && personalScope(scope, string(data[1:])) {
				r.Directory = string(data[1:])
				r.TurnKnown = true
				r.InTurn = data[0] == '1'
			}
		}
		if r.Directory == "" {
			if personalScope(scope, cwd) {
				r.Directory = cwd
			} else if len(legacy) < 32 {
				legacy[lock] = len(rows)
			}
		}
		rows = append(rows, r)
	})
	if len(legacy) > 0 {
		locateLegacy(legacy, rows)
	}
	slices.SortFunc(rows, func(a, b SessionPresence) int { return cmp.Compare(a.ID, b.ID) })
	return rows, err
}

func walkSessions(visit func(string)) error {
	dir, err := stateDir("preferences", "")
	if err != nil {
		return err
	}
	root := filepath.Dir(dir)
	scopes, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, scope := range scopes {
		if !scope.IsDir() || len(scope.Name()) != 64 {
			continue
		}
		if _, err := hex.DecodeString(scope.Name()); err != nil {
			continue
		}
		base := filepath.Join(root, scope.Name())
		if project.CheckHome(base) != nil {
			continue
		}
		rows, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, row := range rows {
			if !row.IsDir() || !sessionID.MatchString(row.Name()) {
				continue
			}
			path := filepath.Join(base, row.Name())
			if project.CheckHome(path) != nil {
				continue
			}
			visit(path)
		}
	}
	return nil
}
