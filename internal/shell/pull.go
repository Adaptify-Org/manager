// Moving a regular development copy to its branch's latest commit at the
// start of a task, only when Manager can prove the copy holds nothing the
// branch lacks.
// Satisfies: S1.21.4.
package shell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"manager/internal/project"
)

// Pull lets this session move its regular development copy to the
// branch's latest commit as it first takes the copy, before the first
// shell call of the Process its record names. The candidates are those
// succeeded reviews recorded for changes of the same instance. Without Pull a
// session never moves a copy.
func (s *Session) Pull(candidates []string) {
	s.pulls, s.merged = true, slices.Clone(candidates)
}

// pullScript reads the copy as a capture does and prints only its base and
// tree. It fails when the copy keeps work a capture never carries in Git's
// own records: a stash or any branch beside the one checked out.
const pullScript = exportTree + `head=$(g symbolic-ref -q HEAD)
test "$(g for-each-ref --format='%(refname)')" = "$head"
`

// pull moves the copy when its content is its starting commit, or exactly
// the tree of one of the session's candidates that was made on that commit
// and that the branch holds. Git checks every ID in the grant's root
// repository; host Git never runs in the copy. Any doubt, error or stop
// leaves the copy as it was, and the command runs either way.
func (s *Session) pull(ctx context.Context, c Config) {
	root := c.store + ".dev"
	if !s.pulls || c.review || !s.record.opening() || project.CheckHome(root) != nil {
		return
	}
	// A move leaves the old repository behind when it cannot remove it, as
	// when a command took a folder's write permission. Each task's first
	// command tries again, and no move starts while it stays, so there is
	// never more than one. RemoveAll follows no link and changes no mode.
	if os.RemoveAll(c.store+".moving") != nil {
		return
	}
	// A move makes the repository a first command makes within one
	// command's deadline, so it gets that much time of its own.
	ctx, cancel := context.WithTimeout(ctx, developDeadline)
	defer cancel()
	d := c.Checkout
	out, err := d.git(ctx, "rev-parse", "--verify", "refs/heads/"+d.Branch+"^{commit}")
	head := strings.TrimSuffix(out, "\n")
	start, ok := c.startCommit()
	if err != nil || !ok || !gitObject.MatchString(head) || start == head {
		return
	}
	if _, err := d.git(ctx, "merge-base", "--is-ancestor", start, head); err != nil {
		return
	}
	data, err := c.transfer(ctx, pullScript)
	base, tree, _ := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\n")
	if err != nil || base != start || !gitObject.MatchString(tree) {
		return
	}
	merged := func(candidate string) bool {
		same, parents, ok := d.commit(ctx, candidate)
		if !ok || same != tree || !slices.Equal(parents, []string{start}) {
			return false
		}
		_, err := d.git(ctx, "merge-base", "--is-ancestor", candidate, head)
		return err == nil
	}
	if same, _, ok := d.commit(ctx, start); (!ok || same != tree) && !slices.ContainsFunc(s.merged, merged) {
		return
	}
	d.move(ctx, c.store, head)
}

// commit reads a commit's tree and parents in the grant's root repository.
func (d Checkout) commit(ctx context.Context, id string) (string, []string, bool) {
	if !gitObject.MatchString(id) {
		return "", nil, false
	}
	out, err := d.git(ctx, "cat-file", "commit", id)
	header, _, _ := strings.Cut(out, "\n\n")
	tree, parents := "", []string{}
	for i, line := range strings.Split(header, "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch {
		case i == 0 && key == "tree":
			tree = value
		case key == "parent":
			parents = append(parents, value)
		}
	}
	return tree, parents, err == nil && gitObject.MatchString(tree)
}

// move makes a new repository at head in a new folder beside the copy,
// with the code that makes a copy, then swaps it with the copy's repo
// folder in one step and removes the old one. The copy's home and tmp and
// every folder beside it stay. A stop or failure before the swap changes
// nothing, and an old repository it cannot remove stays in that folder.
func (d Checkout) move(ctx context.Context, store, head string) {
	root, dir := store+".dev", store+".moving"
	if os.Mkdir(dir, 0700) != nil {
		return
	}
	defer os.RemoveAll(dir)
	for _, sub := range []string{"repo", "home"} {
		if os.Mkdir(filepath.Join(dir, sub), 0700) != nil {
			return
		}
	}
	if d.build(ctx, dir, "instance/"+filepath.Base(root)[:16], "refs/heads/"+d.Branch) != nil {
		return
	}
	// Fetch the branch by name, as when the copy was made, so the next
	// check reads FETCH_HEAD the same way. A branch that moved on since the
	// check waits for the next task.
	if got, ok := fetched(dir); !ok || got != head {
		return
	}
	repo := filepath.Join(root, "repo")
	if info, err := os.Lstat(repo); err != nil || !info.IsDir() || ctx.Err() != nil {
		return
	}
	// Manager's record of the copy's commit holds none until the swap is
	// done, so a failure between them never leaves the old commit beside
	// the new repository. A failed swap puts back what was there.
	old, err := readBase(root)
	if keepBase(root, "") != nil {
		return
	}
	if swap(filepath.Join(dir, "repo"), repo) != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(baseFile(root))
		} else {
			_ = keepBase(root, old)
		}
		return
	}
	_ = keepBase(root, head)
}

// startCommit reads the copy's starting commit from its FETCH_HEAD on the
// host, without Git and without following a link, as copyNotes reads the
// notes. Commands can write the file, so only its form counts here: the one
// line Git writes when Manager fetches the branch from the grant's root.
// Git checks the ID itself.
func (c Config) startCommit() (string, bool) {
	dir, err := openDir(unix.AT_FDCWD, filepath.Dir(c.store), true)
	if err != nil {
		return "", false
	}
	defer unix.Close(dir)
	fds := []int{dir}
	defer func() {
		for _, fd := range fds[1:] {
			unix.Close(fd)
		}
	}()
	for i, name := range []string{filepath.Base(c.store) + ".dev", "repo", ".git"} {
		fd, err := openDir(fds[len(fds)-1], name, i == 0)
		if err != nil {
			return "", false
		}
		fds = append(fds, fd)
	}
	fd, err := unix.Openat(fds[len(fds)-1], "FETCH_HEAD", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	f := os.NewFile(uintptr(fd), "FETCH_HEAD")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", false
	}
	// Git names the source without trailing slashes and then, past five
	// characters, without a trailing .git.
	source := strings.TrimRight(c.Checkout.Root, "/")
	if len(source) > 5 {
		source = strings.TrimSuffix(source, ".git")
	}
	want := "\t\tbranch '" + c.Checkout.Branch + "' of " + source
	// The commit's 40 hex digits and the rest of the line, then the line
	// break and one byte more to see anything after it.
	data, err := io.ReadAll(io.LimitReader(f, int64(40+len(want)+2)))
	line, rest, found := bytes.Cut(data, []byte("\n"))
	if err != nil || !found || len(rest) != 0 || len(line) != 40+len(want) || !gitObject.Match(line[:40]) || string(line[40:]) != want {
		return "", false
	}
	return string(line[:40]), true
}

// opening reports whether this Process's record shows no shell call yet
// but the one now starting: a regular file of whole entries, with no result
// or error, and no command but its last entry, which each call records as
// it starts. A tool server that restarts mid-task opens a new session, and
// this keeps it from moving the copy. A missing, cut or malformed file
// reads as a call.
func (r Record) opening() bool {
	if r.name == "" || project.CheckHome(r.dir) != nil {
		return false
	}
	f, err := os.OpenFile(filepath.Join(r.dir, r.name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return false
	}
	// A run's file never passes outputCap, so a longer one is not its file.
	data, err := io.ReadAll(io.LimitReader(f, outputCap+1))
	if err != nil || len(data) > outputCap {
		return false
	}
	for len(data) > 0 {
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		fields := strings.Fields(string(line))
		if len(fields) != 5 || fields[0] != "===" || fields[4] != "bytes" || slices.Contains([]string{"cut", "result", "error"}, fields[1]) {
			return false
		}
		size, err := strconv.Atoi(fields[3])
		if err != nil || size < 0 || size >= len(rest) || rest[size] != '\n' || fields[1] == "command" && size+1 != len(rest) {
			return false
		}
		data = rest[size+1:]
	}
	return true
}
