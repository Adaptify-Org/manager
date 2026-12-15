// Moving a regular development copy to its branch's latest commit at the
// start of a task, only when Manager can prove the copy holds nothing the
// branch lacks.
// Satisfies: S1.21.4.
package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"manager/internal/project"
	"manager/internal/services"
)

// Pull lets this session move its regular development copy to the
// branch's latest commit as it first takes the copy, before the first
// shell call of the Process its record names. The candidates are those
// succeeded reviews recorded for changes of the same instance. Without Pull a
// session never moves a copy.
func (s *Session) Pull(candidates []string) {
	s.pulls, s.merged = true, slices.Clone(candidates)
}

// pullScript reads the copy as a capture does and prints its base and
// tree, then the line refs when the copy keeps work a capture never
// carries in Git's own records: a detached HEAD, a stash or any branch,
// tag or ref beside the one checked out. A move needs the script to end
// well without that line, as before it needed the script to end well.
const pullScript = exportTree + `head=$(g symbolic-ref -q HEAD) || { echo refs; exit 0; }
test "$(g for-each-ref --format='%(refname)')" = "$head" || echo refs
`

// The words for why a task's first command kept a regular copy behind its
// branch, in the result's copy.kept and in the note the agent sees.
const (
	// keptChanges: its content, the files a capture would carry, is
	// neither its commit nor a tree Manager finds in the branch. Manager
	// compares content, never commit history, so local commits count only
	// through their content.
	keptChanges = "local_changes"
	// keptRefs: its content would let it move, but it has a detached
	// HEAD, a stash, or a branch, tag or ref beside its own.
	keptRefs = "other_refs"
	// keptDiverged: the branch no longer descends from the copy's commit.
	keptDiverged = "diverged"
	// keptLeftover: an earlier move's old repository is still beside it.
	keptLeftover = "move_leftover"
	// keptUnproven: anything else, such as an error, a stop, a
	// .git/FETCH_HEAD other than Manager's record, a file a capture
	// refuses, which a word of its own would need trust in what a command
	// can write to tell apart, or a walk of the branch cut at its bound.
	keptUnproven = "unproven"
)

// pull moves the copy when its content is its starting commit, exactly
// the tree of one of the session's candidates that was made on that commit
// and that the branch holds, or exactly the tree of a commit the branch
// holds after that commit. Git checks every ID in the grant's root
// repository; host Git never runs in the copy. Any doubt, error or stop
// leaves the copy as it was, and the command runs either way. It compares
// the copy's content, the files a capture would carry, never its commit
// history: local commits are kept only through their content, and a move
// discards the copy's own commit history.
//
// It answers the branch's head and, when it kept the copy, the word for
// why. It answers no head when it does not look: in a review copy, a copy
// not yet made, a later command, or a head it cannot read. A word that
// rests on the copy's starting commit counts only when that commit is
// Manager's own record of it, which no command can write; otherwise the
// word is keptUnproven. Learning a word never lets a copy move.
func (s *Session) pull(ctx context.Context, c Config) (head, kept string) {
	root := c.store + ".dev"
	if !s.pulls || c.review || !s.record.opening() || project.CheckHome(root) != nil {
		return "", ""
	}
	// A move makes the repository a first command makes within one
	// command's deadline, so it gets that much time of its own.
	ctx, cancel := context.WithTimeout(ctx, developDeadline)
	defer cancel()
	d := c.Checkout
	out, err := d.git(ctx, "rev-parse", "--verify", "refs/heads/"+d.Branch+"^{commit}")
	if head = strings.TrimSuffix(out, "\n"); err != nil || !gitObject.MatchString(head) {
		return "", ""
	}
	// A move leaves the old repository behind when it cannot remove it, as
	// when a command took a folder's write permission. Each task's first
	// command tries again, and no move starts while it stays, so there is
	// never more than one. RemoveAll follows no link and changes no mode.
	if os.RemoveAll(c.store+".moving") != nil {
		return head, keptLeftover
	}
	start, ok := c.startCommit()
	if !ok {
		return head, keptUnproven
	}
	if start == head {
		return head, ""
	}
	recorded, known := c.base(ctx)
	trusted := known && recorded == start
	// Git's merge-base --is-ancestor ends with 1 for a commit that is no
	// ancestor and with another status for an error.
	var exit *exec.ExitError
	if _, err := d.git(ctx, "merge-base", "--is-ancestor", start, head); err != nil {
		if trusted && ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return head, keptDiverged
		}
		return head, keptUnproven
	}
	data, err := c.transfer(ctx, pullScript)
	base, rest, _ := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\n")
	tree, refs, _ := strings.Cut(rest, "\n")
	if err != nil || base != start || !gitObject.MatchString(tree) || refs != "" && refs != "refs" {
		return head, keptUnproven
	}
	merged := func(candidate string) bool {
		same, parents, ok := d.commit(ctx, candidate)
		if !ok || same != tree || !slices.Equal(parents, []string{start}) {
			return false
		}
		_, err := d.git(ctx, "merge-base", "--is-ancestor", candidate, head)
		return err == nil
	}
	same, _, read := d.commit(ctx, start)
	proven, walked := read && same == tree || slices.ContainsFunc(s.merged, merged), true
	if !proven {
		proven, walked = d.holds(ctx, start, head, tree)
	}
	switch {
	case !proven:
		if !read || !trusted || !walked || ctx.Err() != nil {
			return head, keptUnproven
		}
		return head, keptChanges
	case refs != "":
		if !trusted {
			return head, keptUnproven
		}
		return head, keptRefs
	}
	d.move(ctx, c.store, head)
	// A move that failed or stopped before its swap kept the copy, and the
	// caller finds Manager's record of it still short of head.
	return head, keptUnproven
}

// branchWalk bounds the commits holds reads, newest first. Each takes Git
// about 90 bytes to print, so 10,000 commits are under 1 MiB and a
// fraction of a second, more than any branch moves between two tasks of
// one copy. A copy further behind stays where it is, which loses nothing,
// and its word is keptUnproven.
var branchWalk = 10000

// holds reports whether the branch, after the copy's starting commit and
// up to its head, holds a commit whose tree is exactly the copy's content,
// as when someone took the copy's work as a candidate and committed its
// tree again under a message of their own. Moving then loses nothing a
// capture would carry: that is only the content against the starting
// commit, which the branch holds; the copy's own commit history is gone.
// Git reads the commits in the grant's root repository, by the IDs it checked.
// walked is false when Git failed or stopped, or the walk reached its
// bound without finding one, so nothing proves the branch lacks it.
func (d Checkout) holds(ctx context.Context, start, head, tree string) (found, walked bool) {
	if !gitObject.MatchString(start) || !gitObject.MatchString(head) || !gitObject.MatchString(tree) {
		return false, false
	}
	// rev-list prints each commit's line and then its tree's ID alone on a
	// line; a commit's line never is a bare ID.
	out, err := d.git(ctx, "rev-list", "--max-count="+strconv.Itoa(branchWalk), "--format=%T", head, "^"+start, "--")
	if err != nil {
		return false, false
	}
	commits := 0
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(line, "commit ") {
			commits++
		} else if line == tree {
			return true, true
		}
	}
	return false, commits < branchWalk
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

// Behind answers, once, the copy that this session's first command kept
// behind its branch, or nil.
func (s *Session) Behind() *services.Copy {
	return s.behind.Swap(nil)
}

// shortID is as much of a commit as the note shows: 12 hex digits, as
// Git itself abbreviates in large repositories, read at a glance and in
// practice never shared by two commits of one repository. The result
// holds every digit.
const shortID = 12

// behindNote is what the agent sees after the answer of the command that
// found its copy kept behind its branch: the copy's commit, the branch and
// its head, why and what lets the copy follow the branch.
func behindNote(base, branch, head, kept string) string {
	why := map[string]string{
		keptChanges:  "its content, the files a capture would carry, is not the content of a commit Manager finds in the branch; Manager compares content, not commits, and a move discards your local commit history. It follows the branch at a later task's first command once the branch holds exactly that content, for example when your application merges a candidate of it, or once its files are exactly $MANAGER_BASE again because you no longer need that work: git reset --hard $MANAGER_BASE and git clean -fd, which discard your local commits and new files.",
		keptRefs:     "it has a detached HEAD, a stash, or a branch, tag or ref beside its own. It follows the branch at a later task's first command once its own branch is checked out and is its only ref: see git status, git stash list and git for-each-ref.",
		keptDiverged: "the branch no longer descends from your copy's commit, as after its history was rewritten. Manager never moves such a copy; tell your application, which can start a new copy with another workspace_id once it has taken the work it needs from this one.",
		keptLeftover: "an earlier move left an old repository beside it that Manager could not remove, as when a command took a folder's write permission. It follows the branch at a later task's first command once your operator removes that folder, whose name ends in .moving.",
	}[kept]
	if why == "" {
		why = "Manager could not prove that it holds nothing the branch lacks: a check failed or stopped, .git/FETCH_HEAD is not as Manager wrote it, or the copy holds a file a capture refuses. Each later task's first command checks again; leave .git/FETCH_HEAD alone and remove such files to let it follow the branch."
	}
	return fmt.Sprintf("[Manager kept your copy at %s, behind its branch %s at %s: %s]", base[:shortID], branch, head[:shortID], why)
}
