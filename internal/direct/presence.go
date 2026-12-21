// Satisfies: S2.7.6.
package direct

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"manager/internal/project"
)

// ActiveSessions lists only saved session identifiers. Never open a transcript
// or use a PID as proof that a session still has an owner.
func ActiveSessions() ([]string, error) {
	var ids []string
	err := walkSessions(func(path string) {
		f, err := os.OpenFile(filepath.Join(path, "lock"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return
		}
		info, err := f.Stat()
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) && syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == syscall.EWOULDBLOCK {
			ids = append(ids, filepath.Base(path))
		}
		f.Close()
	})
	slices.Sort(ids)
	return ids, err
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
