package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Only the process launch folder is browsable. In particular there is no
// constructor accepting a path from another chat, the Board or a transcript.
type boardRoot struct {
	dir  string
	info os.FileInfo
}

func currentBoardRoot() boardRoot {
	dir, err := os.Getwd()
	if err != nil {
		return boardRoot{}
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return boardRoot{}
	}
	r := boardRoot{dir: dir}
	st, err := os.Stat(".")
	if err != nil || dir == "/" {
		return r
	}
	home, _ := os.UserHomeDir()
	state, _ := managerHome()
	for _, private := range []string{home, state} {
		if info, err := os.Stat(private); err == nil && os.SameFile(info, st) {
			return r
		}
	}
	if base, err := filepath.EvalSymlinks(state); err == nil && (strings.HasPrefix(dir, base+"/") || strings.HasPrefix(base, dir+"/")) {
		// The private session store must not be listed as project files.
		return r
	}
	r.info = st
	return r
}

type checkoutView struct {
	observed        time.Time
	branch, problem string
	linked          bool
	changes         []pathChange
	total           int
	tree            map[string]folderPage
	labels          map[string]string
}
type pathChange struct{ code, path string }
type folderPage struct {
	entries              []os.DirEntry
	partial, unavailable bool
}

// Read one level per explicit expansion. Never recurse into an entry on its
// own, follow a directory link, or fall back to walking a tree on Git failure.
func readFolder(root *os.Root, name string) folderPage {
	bad := folderPage{unavailable: true}
	if !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return bad
	}
	path := "."
	for part := range strings.SplitSeq(name, "/") {
		if part != "." && strings.HasPrefix(part, ".") {
			return bad
		}
		path = filepath.Join(path, part)
		if st, err := root.Lstat(path); err != nil || !st.IsDir() {
			return bad
		}
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return bad
	}
	defer f.Close()
	entries, err := f.ReadDir(257)
	if err != nil && err != io.EOF {
		return bad
	}
	page := folderPage{partial: len(entries) > 256}
	for _, e := range entries[:min(len(entries), 256)] {
		if !strings.HasPrefix(e.Name(), ".") {
			page.entries = append(page.entries, e)
		}
	}
	slices.SortFunc(page.entries, func(a, b os.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name(), b.Name())
	})
	return page
}

func (r boardRoot) inspect(ctx context.Context, folders []string) checkoutView {
	v := checkoutView{problem: "Folder unavailable"}
	if r.info == nil {
		v.problem = "Folder inspection disabled"
		return v
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return v
	}
	defer root.Close()
	st, err := root.Stat(".")
	if err != nil || !os.SameFile(st, r.info) {
		return v
	}
	dir, err := os.Stat(r.dir)
	if err != nil || !os.SameFile(dir, st) {
		return v
	}
	v.tree = map[string]folderPage{}
	for _, name := range folders {
		v.tree[name] = readFolder(root, name)
	}
	v.inspectGit(ctx, r.dir)
	v.observed = time.Now()
	if len(v.tree) > 0 {
		v.labelChanges()
	}
	return v
}

// Annotate only visible levels using the same snapshot as Changes. Do
// not open paths from Git, or report a partial count as a complete one.
func (v *checkoutView) labelChanges() {
	if v.total != len(v.changes) {
		return
	}
	v.labels = map[string]string{}
	counts := map[string]int{}
	for _, change := range v.changes {
		dir, rest := ".", change.path
		for {
			if _, shown := v.tree[dir]; !shown {
				break
			}
			part, tail, ok := strings.Cut(rest, "/")
			if !ok {
				v.labels[change.path] = " · " + change.code
				break
			}
			dir, rest = filepath.Join(dir, part), tail
			counts[dir]++
		}
	}
	for dir, n := range counts {
		v.labels[dir] = fmt.Sprintf(" · %d changed", n)
	}
}

func smallMetadata(path string, limit int64) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return "", os.ErrInvalid
	}
	return string(data), nil
}

// Admit a normal .git directory or a linked worktree with a reciprocal
// pointer. A text file named .git is not authority to browse another project.
func checkoutDirs(dot string, info os.FileInfo) (git, common string) {
	if info.IsDir() {
		return dot, dot
	}
	if !info.Mode().IsRegular() {
		return "", ""
	}
	raw, err := smallMetadata(dot, 4096)
	target, ok := strings.CutPrefix(strings.TrimSuffix(raw, "\n"), "gitdir: ")
	if err != nil || !ok {
		return "", ""
	}
	resolve := func(base, name string) string {
		if !filepath.IsAbs(name) {
			name = filepath.Join(base, name)
		}
		return filepath.Clean(name)
	}
	git = resolve(filepath.Dir(dot), target)
	parent := filepath.Dir(git)
	common = filepath.Dir(parent)
	if filepath.Base(parent) != "worktrees" || filepath.Base(common) != ".git" {
		return "", ""
	}
	if real, err := filepath.EvalSymlinks(git); err != nil || real != git {
		return "", ""
	}
	back, err := smallMetadata(filepath.Join(git, "gitdir"), 4096)
	if err != nil || resolve(git, strings.TrimSuffix(back, "\n")) != dot {
		return "", ""
	}
	base, err := smallMetadata(filepath.Join(git, "commondir"), 4096)
	if err != nil || resolve(git, strings.TrimSuffix(base, "\n")) != common {
		return "", ""
	}
	return git, common
}

func (v *checkoutView) inspectGit(ctx context.Context, dir string) {
	v.problem = "Git unavailable"
	top := dir
	var git, common string
	for top != "/" {
		dot := filepath.Join(top, ".git")
		info, err := os.Lstat(dot)
		if err == nil {
			git, common = checkoutDirs(dot, info)
			if git == "" {
				return
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return
		}
		top = filepath.Dir(top)
	}
	if git == "" {
		v.problem = "Not a Git checkout"
		return
	}
	v.linked = git != common
	for _, name := range []string{"objects", "info"} {
		st, err := os.Lstat(filepath.Join(common, name))
		if name == "info" && os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.IsDir() {
			return
		}
	}
	// A normal `git status` can execute a clean/process filter from local
	// config. Give system Git only refs, objects, HEAD and the read-only index;
	// no repository config, external helpers, hooks, user settings or fetches.
	meta, err := os.MkdirTemp("", "manager-view-")
	if err != nil {
		return
	}
	defer os.RemoveAll(meta)
	head, err := smallMetadata(filepath.Join(git, "HEAD"), 4096)
	if err != nil || os.WriteFile(filepath.Join(meta, "HEAD"), []byte(head), 0600) != nil {
		return
	}
	for _, name := range []string{"refs", "packed-refs"} {
		path := filepath.Join(common, name)
		info, err := os.Lstat(path)
		if name == "packed-refs" && os.IsNotExist(err) {
			continue
		}
		if err != nil || !(name == "refs" && info.IsDir() || name == "packed-refs" && info.Mode().IsRegular()) || os.Symlink(path, filepath.Join(meta, name)) != nil {
			return
		}
	}
	if exclude, err := smallMetadata(filepath.Join(common, "info/exclude"), 256<<10); err == nil {
		if os.Mkdir(filepath.Join(meta, "info"), 0700) != nil || os.WriteFile(filepath.Join(meta, "info/exclude"), []byte(exclude), 0600) != nil {
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}
	index := filepath.Join(git, "index")
	if info, err := os.Lstat(index); !os.IsNotExist(err) && (err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/git", "--no-optional-locks", "--no-replace-objects", "--literal-pathspecs",
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false",
		"status", "--porcelain=v2", "--branch", "--no-ahead-behind", "--no-renames", "--ignore-submodules=all",
		"--untracked-files=all", "-z", "--", ".")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_WORK_TREE=" + top,
		"GIT_DIR=" + meta, "GIT_OBJECT_DIRECTORY=" + filepath.Join(common, "objects"), "GIT_INDEX_FILE=" + index}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(out, 1<<20))
	out.Close()
	if cmd.Wait() != nil || err != nil || len(data) >= 1<<20 {
		return
	}
	prefix := ""
	if top != dir {
		prefix = strings.TrimPrefix(dir, top+"/") + "/"
	}
	v.parseStatus(string(data), prefix)
}

// Porcelain v2 is NUL-delimited: spaces, arrows and newlines are path data.
func (v *checkoutView) parseStatus(data, prefix string) {
	var branch, oid string
	var changes []pathChange
	total := 0
	for line := range strings.SplitSeq(data, "\x00") {
		if line == "" {
			continue
		}
		if value, ok := strings.CutPrefix(line, "# branch.head "); ok {
			branch = value
			continue
		}
		if value, ok := strings.CutPrefix(line, "# branch.oid "); ok {
			oid = value
			continue
		}
		var code, name string
		switch line[0] {
		case '1', 'u':
			n := 9
			if line[0] == 'u' {
				n = 11
			}
			parts := strings.SplitN(line, " ", n)
			if len(parts) != n || len(parts[1]) != 2 {
				return
			}
			code, name = parts[1], parts[n-1]
		case '?':
			if !strings.HasPrefix(line, "? ") {
				return
			}
			// Even -uall reports an untracked nested repository as dir/.
			code, name = "??", strings.TrimSuffix(line[2:], "/")
		default:
			return
		}
		name, ok := strings.CutPrefix(name, prefix)
		if !ok || !filepath.IsLocal(name) || filepath.Clean(name) != name {
			return
		}
		total++
		if len(changes) < 512 {
			changes = append(changes, pathChange{code, name})
		}
	}
	if branch == "" {
		return
	}
	if branch == "(detached)" {
		branch = "detached " + oid[:min(len(oid), 8)]
	}
	v.branch, v.total, v.changes, v.problem = branch, total, changes, ""
}
