// Satisfies: S2.7.6.
package direct

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Only the live TUI holds file contents, in memory. A saved transcript can
// neither supply restoration paths nor replay a confirmation. Don't touch
// the user's Git index or use checkout/reset to undo a dirty worktree.
const maxUndoFile = 1 << 20
const maxUndoBytes = 64 << 20

type fileVersion struct {
	mode os.FileMode
	data []byte
}

func (v fileVersion) equal(w fileVersion) bool {
	return v.mode == w.mode && bytes.Equal(v.data, w.data) && (v.data == nil) == (w.data == nil)
}

type delta struct{ before, after fileVersion }
type changes map[string]delta
type snapshot map[string]fileVersion

type undoLog struct {
	stack    []changes
	current  changes
	disabled string
	bytes    int
}

func trackable(name string) bool {
	if !filepath.IsLocal(name) || !utf8.ValidString(name) || filepath.Clean(name) != name {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return false
		}
		switch seg {
		case "node_modules", "vendor", "__pycache__", "dist", "target", "build", "bin":
			return false
		}
	}
	switch filepath.Ext(name) {
	case ".pem", ".key", ".p12", ".pfx":
		return false
	}
	return true
}

// git ls-files enumerates tracked and non-ignored untracked paths only. If
// this is not a repository, scan regular non-hidden project files directly.
func snapshotFiles(cwd string) (snapshot, error) {
	home, _ := os.UserHomeDir()
	if cwd == "/" || cwd == home {
		return nil, errors.New("no undo at home or filesystem root")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	snap := snapshot{}
	total := 0
	add := func(name string) error {
		if name == "" || !trackable(name) {
			return nil
		}
		info, e := root.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() || info.Size() > maxUndoFile {
			snap[name] = fileVersion{mode: os.ModeIrregular}
			return nil
		}
		total += int(info.Size())
		if total > maxUndoBytes || len(snap) > 30000 {
			return errors.New("workspace exceeds undo limits")
		}
		data, err := inputFile(root, name, maxUndoFile)
		if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			snap[name] = fileVersion{mode: os.ModeIrregular}
			return nil
		}
		snap[name] = fileVersion{info.Mode().Perm(), data}
		return nil
	}
	inGit := false
	for d := cwd; d != "/"; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			inGit = true
			break
		}
	}
	if inGit {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", ".")
		cmd.Dir = cwd
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		list, err := cmd.Output()
		if err != nil {
			return nil, errors.New("cannot list project files")
		}
		for _, name := range strings.Split(string(list), "\x00") {
			if err := add(name); err != nil {
				return nil, err
			}
		}
	} else {
		err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if name != "." && !trackable(name) {
					return fs.SkipDir
				}
				return nil
			}
			return add(name)
		})
		if err != nil {
			return nil, err
		}
	}
	return snap, nil
}

func (u *undoLog) record(before, after snapshot) {
	if u.current == nil {
		u.current = changes{}
	}
	for path, b := range after {
		if _, ok := before[path]; !ok && b.data != nil {
			before[path] = fileVersion{}
		}
	}
	for path, a := range before {
		b, exists := after[path]
		if exists && b.data == nil || a.data == nil && a.mode != 0 {
			continue
		}
		if a.equal(b) {
			continue
		}
		if prior, ok := u.current[path]; ok {
			if !prior.after.equal(a) {
				u.disabled = "intervening edit in " + path
				return
			}
			a = prior.before
		}
		if a.equal(b) {
			delete(u.current, path)
		} else {
			u.current[path] = delta{a, b}
		}
	}
}
func changeSize(c changes) int {
	n := 0
	for _, v := range c {
		n += len(v.before.data) + len(v.after.data)
	}
	return n
}
func (u *undoLog) finish() {
	if u.disabled != "" {
		u.current = nil
		return
	}
	if len(u.current) == 0 {
		return
	}
	u.stack = append(u.stack, u.current)
	u.bytes += changeSize(u.current)
	u.current = nil
	for len(u.stack) > 1 && (u.bytes > maxUndoBytes || len(u.stack) > 50) {
		u.bytes -= changeSize(u.stack[0])
		u.stack[0] = nil
		u.stack = u.stack[1:]
	}
}
func (u *undoLog) wrap(cwd string, run func() (string, error)) (string, error) {
	if u.disabled != "" {
		return run()
	}
	before, err := snapshotFiles(cwd)
	if err != nil {
		u.disabled = err.Error()
		return run()
	}
	output, toolErr := run()
	after, err := snapshotFiles(cwd)
	if err != nil {
		u.disabled = err.Error()
	} else {
		u.record(before, after)
	}
	return output, toolErr
}

func matchesFile(r *os.Root, path string, want fileVersion) bool {
	if want.data == nil {
		_, err := r.Lstat(path)
		return errors.Is(err, os.ErrNotExist)
	}
	b, e := inputFile(r, path, maxUndoFile)
	if e != nil {
		return false
	}
	st, e := r.Lstat(path)
	return e == nil && st.Mode().Perm() == want.mode && bytes.Equal(b, want.data)
}

// Replace only a byte-for-byte match. Move the old version aside first;
// O_EXCL means even a concurrent new file is never silently overwritten.
func replaceVersion(r *os.Root, path string, d delta) error {
	if !matchesFile(r, path, d.after) {
		return fmt.Errorf("changed since the turn: %s", path)
	}
	backup := ""
	if d.after.data != nil {
		backup = filepath.Join(filepath.Dir(path), ".manager-backup-"+rand.Text())
		if err := r.Rename(path, backup); err != nil {
			return err
		}
		if !matchesFile(r, backup, d.after) {
			return fmt.Errorf("file changed concurrently; preserved as %s", backup)
		}
	}
	if d.before.data != nil {
		f, err := r.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, err = f.Write(d.before.data)
			if err == nil {
				err = f.Chmod(d.before.mode)
			}
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			if backup != "" {
				if e := r.Link(backup, path); e == nil {
					_ = r.Remove(backup)
				} else {
					return fmt.Errorf("%w; original preserved at %s", err, backup)
				}
			}
			return err
		}
	}
	if backup != "" {
		return r.Remove(backup)
	}
	return nil
}

func (chat *Chat) Undo(apply bool) (string, error) {
	if chat.c == nil || chat.c.undo == nil {
		return "", errors.New("undo is available in live interactive chat")
	}
	u := chat.c.undo
	if u.disabled != "" {
		return "", fmt.Errorf("undo unavailable: %s", u.disabled)
	}
	if len(u.stack) == 0 {
		return "", errors.New("no tracked text changes this session")
	}
	c := u.stack[len(u.stack)-1]
	var paths []string
	for path := range c {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	root, err := os.OpenRoot(chat.c.cwd)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var preview strings.Builder
	fmt.Fprint(&preview, "Undo last tracked turn · text files only. Conversation, Git index and external effects stay unchanged.\n")
	for _, name := range paths {
		d := c[name]
		if !matchesFile(root, name, d.after) {
			return "", fmt.Errorf("undo blocked by later edits: %s", name)
		}
		if parent, err := root.Stat(filepath.Dir(name)); err != nil || !parent.IsDir() {
			return "", fmt.Errorf("parent directory missing: %s", name)
		}
		action := "restore"
		if d.before.data == nil {
			action = "remove created"
		} else if d.after.data == nil {
			action = "recover deleted"
		}
		fmt.Fprintf(&preview, "%s %q\n", action, name)
	}
	if !apply {
		return preview.String(), nil
	}
	for i, path := range paths {
		if err := replaceVersion(root, path, c[path]); err != nil {
			for j := i - 1; j >= 0; j-- {
				p := paths[j]
				d := c[p]
				err = errors.Join(err, replaceVersion(root, p, delta{d.after, d.before}))
			}
			return "", err
		}
	}
	u.bytes -= changeSize(c)
	u.stack[len(u.stack)-1] = nil
	u.stack = u.stack[:len(u.stack)-1]
	return fmt.Sprintf("Undid changes to %d files", len(paths)), nil
}
