package shell

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A record opens a task only while its one command is its last entry: a
// command that started and never ended followed by a new one, or a
// command after the cut entry of a full record, reads as an earlier call,
// so the copy stays.
// Verifies: S1.21.4.
func TestOpening(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(tmp, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{1})
	begin := func() Record {
		r := c.Record(rand.Text(), time.Now())
		r.Start("main", "openai/gpt-5")
		return r
	}
	r := begin()
	r.Command("ls")
	if !r.opening() {
		t.Fatal("the first command did not open the task")
	}
	r.Command("pwd")
	if r.opening() {
		t.Fatal("a command after one that never ended opened the task")
	}
	// The record's own writer adds only the end after a cut, so write the
	// cut entry and a command after it as they would read.
	r = begin()
	f, err := os.OpenFile(filepath.Join(r.dir, r.name), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []part{{"cut", []byte(recordCut)}, {"command", []byte("ls")}} {
		fmt.Fprintf(f, "%s%s\n", e.header(time.Now(), len(e.body)), e.body)
	}
	f.Close()
	if r.opening() {
		t.Fatal("a command after a cut opened the task")
	}
}

// A regular copy moves to the branch's latest commit at the first command
// of a task only when Manager proves it holds nothing the branch lacks:
// its content is its starting commit, or exactly a recorded candidate made
// on that commit that the branch has merged. Its notes, home, temp folder,
// record and output folder stay, and its next capture holds only new work.
// A copy with any other work, a candidate not merged, a change no review
// recorded, a branch that no longer descends from its start, a starting
// commit it cannot confirm, a later command of the same task and a review
// copy all stay. A stop before the swap changes nothing. A copy an
// earlier build made, on a runner/ branch, captures and moves as any copy,
// and the move puts it on an instance/ branch.
// Verifies: S1.21.4.
func TestPull(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source, outside := filepath.Join(tmp, "source"), filepath.Join(tmp, "outside")
	if err := os.Mkdir(source, 0700); err != nil || os.Mkdir(outside, 0700) != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@localhost", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@localhost"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	// advance commits one new file on the branch and returns its head.
	advance := func(name string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(source, name), []byte(name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", name)
		git("commit", "-qm", name)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "main")
	head := advance("hello")
	key := byte(0)
	newCopy := func() Config {
		key++
		c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{key})
		t.Cleanup(func() { dropTemp(c.store + ".dev") })
		return c
	}
	// A task is a new Process: its record opens with no shell call, and
	// each command it runs is recorded as the tool server records it: as
	// it starts, and its answer once it ends.
	type task struct {
		s *Session
		r Record
	}
	begin := func(c Config, candidates ...string) task {
		r := c.Record(rand.Text(), time.Now())
		r.Start("main", "openai/gpt-5")
		s := &Session{}
		s.Record(r)
		s.Pull(candidates)
		t.Cleanup(s.Close)
		return task{s, r}
	}
	run := func(p task, c Config, script string) string {
		t.Helper()
		p.r.Command(script)
		got, err := p.s.develop(t.Context(), c, script)
		if err != nil {
			t.Fatal(script, err)
		}
		p.r.Result(got, nil)
		return got
	}
	// at returns the copy's starting commit and its repo folder.
	at := func(c Config) (string, os.FileInfo) {
		t.Helper()
		start, _ := c.startCommit()
		info, err := os.Lstat(c.store + ".dev/repo")
		if err != nil {
			t.Fatal(err)
		}
		return start, info
	}
	stays := func(c Config, start string, repo os.FileInfo) {
		t.Helper()
		if now, info := at(c); now != start || !os.SameFile(info, repo) {
			t.Fatal("the copy moved", now, start)
		}
	}
	moved := func(c Config, start string, repo os.FileInfo) {
		t.Helper()
		if now, info := at(c); now != start || os.SameFile(info, repo) {
			t.Fatal("the copy did not move", now, start)
		}
	}

	t.Run("clean", func(t *testing.T) {
		c := newCopy()
		root := c.store + ".dev"
		p := begin(c)
		run(p, c, "echo notes >$HOME/MEMORY.md; echo kept >$TMPDIR/kept; seq 1 100000")
		p.s.Close()
		start, repo := at(c)
		if start != head {
			t.Fatal("the copy starts at", start, head)
		}
		// A copy at the branch's latest commit stays.
		p = begin(c)
		run(p, c, "true")
		p.s.Close()
		stays(c, start, repo)
		head = advance("one")
		folders := map[string]os.FileInfo{}
		for _, name := range []string{root, root + "/home", root + "/tmp", c.store + ".out", c.store + ".record"} {
			if folders[name], err = os.Lstat(name); err != nil {
				t.Fatal(err)
			}
		}
		p = begin(c)
		if got := run(p, c, `cat one $HOME/MEMORY.md "$TMPDIR/kept"; git status --porcelain; git log -1 --format=%H`); got != "exit=0\none\nnotes\nkept\n"+head+"\n" {
			t.Fatal(got)
		}
		moved(c, head, repo)
		for name, before := range folders {
			if after, err := os.Lstat(name); err != nil || !os.SameFile(before, after) {
				t.Fatal("replaced", name, err)
			}
		}
		if files, err := os.ReadDir(c.store + ".record"); err != nil || len(files) != 3 {
			t.Fatal("lost the record of earlier runs", files, err)
		}
		if !ownLink(tempLink(root), root+"/tmp") {
			t.Fatal("lost the temp link")
		}
		if _, err := os.Lstat(c.store + ".moving"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("left the old repository", err)
		}
		// A later command of the same task never moves the copy, nor does
		// a new session of a Process that has made a shell call.
		_, repo = at(c)
		advance("two")
		run(p, c, "test ! -e two")
		p.s.Close()
		again := &Session{}
		defer again.Close()
		again.Record(p.r)
		again.Pull(nil)
		if got, err := again.develop(t.Context(), c, "test ! -e two"); err != nil || got != "exit=0\n" {
			t.Fatal(got, err)
		}
		again.Close()
		stays(c, head, repo)
		if change, err := c.Capture(t.Context()); err != nil || change.ID != "none" {
			t.Fatal("capture after the move", change.ID, err)
		}
	})

	t.Run("work stays", func(t *testing.T) {
		head = git("rev-parse", "HEAD")
		local := fmt.Sprintf(`git commit -q --allow-empty -m mine && printf '%%s\t\tbranch '"'main'"' of %%s\n' "$(git rev-parse HEAD)" %s >.git/FETCH_HEAD`, quote(source))
		cases := map[string]string{
			"edit":            "echo changed >hello",
			"new file":        "echo new >extra",
			"local commit":    "echo changed >hello && git commit -qam local",
			"stash":           "echo changed >hello && git stash -q && git diff --quiet",
			"branch":          "git checkout -qb side && echo side >side && git add side && git commit -qm side && git checkout -q -",
			"malformed start": "printf 'nonsense\\n' >.git/FETCH_HEAD",
			"own start":       local,
			"linked start":    "mv .git/FETCH_HEAD .git/real && ln -s real .git/FETCH_HEAD",
			// The same commit and branch name, fetched from another repository.
			"other source": `other="$TMPDIR/other" && git init -q --bare "$other" && git -C "$other" fetch -q --update-shallow "$PWD" HEAD:refs/heads/main && git fetch -q --update-shallow "$other" main && test "$(git rev-parse FETCH_HEAD)" = "$(git rev-parse HEAD)"`,
			"detached":     "git checkout -q --detach",
			"tag":          "git tag v1",
			"other ref":    "git update-ref refs/keep/one HEAD",
			// A file the capture refuses fails the read, so the copy stays.
			"refused file": "echo KEY=1 >.env",
		}
		copies := map[string]Config{}
		for name, setup := range cases {
			c := newCopy()
			p := begin(c)
			if got := run(p, c, setup); got != "exit=0\n" {
				t.Fatal(name, got)
			}
			p.s.Close()
			copies[name] = c
		}
		before := map[string]os.FileInfo{}
		starts := map[string]string{}
		for name, c := range copies {
			starts[name], before[name] = at(c)
		}
		advance("three")
		for name, c := range copies {
			p := begin(c)
			run(p, c, "true")
			p.s.Close()
			if now, info := at(c); now != starts[name] || !os.SameFile(info, before[name]) {
				t.Fatal(name, "moved")
			}
		}
		if got := run(begin(copies["stash"], ""), copies["stash"], "git stash list | wc -l | tr -d ' '"); got != "exit=0\n1\n" {
			t.Fatal("lost the stash", got)
		}
	})

	t.Run("candidate", func(t *testing.T) {
		head = git("rev-parse", "HEAD")
		c := newCopy()
		p := begin(c)
		run(p, c, "echo work >work && git add work && git commit -qm work && echo more >hello")
		p.s.Close()
		change, err := c.Capture(t.Context())
		if err != nil || len(change.ID) != 64 || change.base != head {
			t.Fatal("capture", err)
		}
		candidate, status := c.Check(t.Context(), change, true)
		if status != "passed" {
			t.Fatal(status)
		}
		start, repo := at(c)
		// A candidate that the branch has not merged leaves the copy.
		advance("four")
		p = begin(c, candidate)
		run(p, c, "true")
		p.s.Close()
		stays(c, start, repo)
		// The application merges it as a merge commit. A captured change
		// that no review recorded still leaves the copy, even though the
		// branch holds its content, as does a candidate that is not one.
		git("fetch", "-q", filepath.Join(filepath.Dir(c.store), candidate+".bundle"), "refs/heads/candidate")
		git("merge", "-q", "--no-ff", "-m", "merge", candidate)
		merge := git("rev-parse", "HEAD")
		p = begin(c, strings.Repeat("e", 40), "../"+candidate[3:])
		run(p, c, "true")
		p.s.Close()
		stays(c, start, repo)
		p = begin(c, strings.Repeat("e", 40), candidate)
		if got := run(p, c, "cat work hello; git status --porcelain"); got != "exit=0\nwork\nmore\n" {
			t.Fatal(got)
		}
		moved(c, merge, repo)
		// The next capture holds only work done after the move.
		run(p, c, "echo next >next")
		p.s.Close()
		next, err := c.Capture(t.Context())
		if err != nil || next.base != merge || !strings.Contains(string(next.patch), "b/next") || strings.Contains(string(next.patch), "b/work") || strings.Contains(string(next.patch), "b/hello") {
			t.Fatal("next capture", err, string(next.patch))
		}
		// A review copy never moves.
		review := c.Bind(tmp, [32]byte{200}).Review("unique")
		cleanup, err := review.Stage(t.Context(), change)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		fetched := review.store + ".dev/repo/.git/FETCH_HEAD"
		before, err := os.ReadFile(fetched)
		_, repo = at(review)
		if err != nil || !strings.HasPrefix(string(before), change.base+"\t") {
			t.Fatal("review start", string(before), err)
		}
		p = begin(review)
		run(p, review, "true")
		if after, err := os.ReadFile(fetched); err != nil || string(after) != string(before) {
			t.Fatal("the review copy moved", string(after), err)
		}
		stays(review, "", repo)
	})

	t.Run("candidate shapes", func(t *testing.T) {
		start := git("rev-parse", "HEAD")
		c := newCopy()
		p := begin(c)
		run(p, c, "echo shaped >shaped")
		p.s.Close()
		_, repo := at(c)
		// The copy's content as a commit made on its starting commit, and
		// three that the branch holds but that do not prove the copy: one
		// on another parent, one with two parents and one with other files.
		git("checkout", "-q", "-b", "shaped", start)
		good := advance("shaped")
		git("checkout", "-q", "main")
		tree, other := git("rev-parse", good+"^{tree}"), git("rev-parse", start+"^")
		parent := git("commit-tree", tree, "-p", other, "-m", "other parent")
		two := git("commit-tree", tree, "-p", start, "-p", other, "-m", "two parents")
		files := git("commit-tree", start+"^{tree}", "-p", start, "-m", "other files")
		git("merge", "-q", "-s", "ours", "--no-ff", "-m", "hold", parent, two, files)
		p = begin(c, parent, two, files)
		run(p, c, "true")
		p.s.Close()
		stays(c, start, repo)
		git("merge", "-q", "--no-ff", "-m", "merge", good)
		head = git("rev-parse", "HEAD")
		p = begin(c, parent, two, files, good)
		if got := run(p, c, "cat shaped"); got != "exit=0\nshaped\n" {
			t.Fatal(got)
		}
		p.s.Close()
		moved(c, head, repo)
	})

	t.Run("leftover", func(t *testing.T) {
		head = git("rev-parse", "HEAD")
		c := newCopy()
		left := c.store + ".moving"
		t.Cleanup(func() {
			_ = os.Chmod(c.store+".dev/repo/locked", 0700)
			_ = os.Chmod(left+"/repo/locked", 0700)
		})
		// A command takes a folder's write permission, so Manager cannot
		// remove the old repository once the copy has moved.
		p := begin(c)
		run(p, c, "mkdir -p locked/inner && chmod 500 locked")
		p.s.Close()
		_, repo := at(c)
		head = advance("seven")
		p = begin(c)
		run(p, c, "cat seven")
		p.s.Close()
		moved(c, head, repo)
		if _, err := os.Lstat(left + "/repo/locked/inner"); err != nil {
			t.Fatal("no old repository left", err)
		}
		// While it stays, no copy moves; each task's first command tries to
		// remove it again, and the copy moves once it is gone.
		_, repo = at(c)
		next := advance("eight")
		p = begin(c)
		run(p, c, "test ! -e eight")
		p.s.Close()
		stays(c, head, repo)
		if err := os.Chmod(left+"/repo/locked", 0700); err != nil {
			t.Fatal(err)
		}
		p = begin(c)
		run(p, c, "cat eight")
		p.s.Close()
		moved(c, next, repo)
		if _, err := os.Lstat(left); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("left the old repository", err)
		}
		head = next
	})

	t.Run("earlier branch", func(t *testing.T) {
		head = git("rev-parse", "HEAD")
		c := newCopy()
		name := filepath.Base(c.store + ".dev")[:16]
		p := begin(c)
		if got := run(p, c, "git branch --show-current && git branch -m runner/"+name+" && echo old >old"); got != "exit=0\ninstance/"+name+"\n" {
			t.Fatal(got)
		}
		p.s.Close()
		if change, err := c.Capture(t.Context()); err != nil || len(change.ID) != 64 || change.base != head || !strings.Contains(string(change.patch), "b/old") {
			t.Fatal("capture on the earlier branch", err)
		}
		p = begin(c)
		run(p, c, "rm old")
		p.s.Close()
		_, repo := at(c)
		head = advance("prefix")
		p = begin(c)
		if got := run(p, c, "cat prefix; git branch --show-current; git status --porcelain"); got != "exit=0\nprefix\ninstance/"+name+"\n" {
			t.Fatal("the copy on the earlier branch did not move", got)
		}
		p.s.Close()
		moved(c, head, repo)
	})

	t.Run("branch", func(t *testing.T) {
		head = git("rev-parse", "HEAD")
		c := newCopy()
		p := begin(c)
		run(p, c, "true")
		p.s.Close()
		start, repo := at(c)
		// A branch that no longer descends from the copy's start leaves
		// it, even with the same files.
		orphan := git("commit-tree", head+"^{tree}", "-m", "orphan")
		git("update-ref", "refs/heads/main", orphan)
		p = begin(c)
		run(p, c, "true")
		p.s.Close()
		stays(c, start, repo)
		git("update-ref", "refs/heads/main", head)
		// A stop before the swap changes nothing, nor does a branch that
		// moves on between the check and the fetch, which brings another
		// commit than the one checked.
		head = advance("five")
		stopped, stop := context.WithCancel(t.Context())
		stop()
		c.Checkout.move(stopped, c.store, head)
		c.Checkout.move(t.Context(), c.store, start)
		stays(c, start, repo)
		// A repo that is not a folder, such as a link a command planted, is
		// left as it is.
		root := c.store + ".dev"
		if err := os.Rename(root+"/repo", root+"/real"); err != nil || os.Symlink("real", root+"/repo") != nil {
			t.Fatal(err)
		}
		c.Checkout.move(t.Context(), c.store, head)
		if dest, err := os.Readlink(root + "/repo"); err != nil || dest != "real" {
			t.Fatal("replaced a planted link", dest, err)
		}
		if err := os.Remove(root + "/repo"); err != nil || os.WriteFile(root+"/repo", nil, 0600) != nil {
			t.Fatal(err)
		}
		c.Checkout.move(t.Context(), c.store, head)
		if info, err := os.Lstat(root + "/repo"); err != nil || !info.Mode().IsRegular() {
			t.Fatal("replaced a file", err)
		}
		if err := os.Remove(root + "/repo"); err != nil || os.Rename(root+"/real", root+"/repo") != nil {
			t.Fatal(err)
		}
		stays(c, start, repo)
		if _, err := os.Lstat(c.store + ".moving"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("left a folder", err)
		}
		p = begin(c)
		if _, err := p.s.develop(stopped, c, "true"); err == nil {
			t.Fatal("ran after a stop")
		}
		p.s.Close()
		stays(c, start, repo)
	})

	t.Run("hidden", func(t *testing.T) {
		head = git("rev-parse", "HEAD")
		c := newCopy()
		p := begin(c)
		// The copy's own Git settings would run these on the host, outside
		// the sandbox, and leave a file outside the copy. In the sandbox
		// they cannot. A file the copy's own exclude rule hides is no part
		// of what a capture carries, so the move drops it.
		setup := fmt.Sprintf(`out=%s
git config core.fsmonitor "touch $out/fsmonitor 2>/dev/null; true"
git config filter.trap.clean "touch $out/clean 2>/dev/null; cat"
git config filter.trap.smudge "touch $out/smudge 2>/dev/null; cat"
git config core.hooksPath .git/hooks
mkdir -p .git/hooks .git/info && printf '#!/bin/sh\ntouch %%s/hook\n' "$out" >.git/hooks/post-checkout && chmod +x .git/hooks/post-checkout
echo '* filter=trap' >.git/info/attributes
echo secret >secret && echo secret >>.git/info/exclude
git status --porcelain 2>/dev/null`, quote(outside))
		if got := run(p, c, setup); got != "exit=0\n" {
			t.Fatal(got)
		}
		p.s.Close()
		_, repo := at(c)
		head = advance("six")
		p = begin(c)
		if got := run(p, c, "cat six; test ! -e secret"); got != "exit=0\nsix\n" {
			t.Fatal(got)
		}
		p.s.Close()
		moved(c, head, repo)
		if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
			t.Fatal("Git ran outside the sandbox", files, err)
		}
	})

	// Each command sees in $MANAGER_BASE the commit Manager recorded beside
	// the copy: its start, its new start after a move, and in a review copy
	// the change's base. Git in the copy reads it. No command can read or
	// write the record, and rewriting the copy's FETCH_HEAD changes nothing.
	// A copy made by an earlier build takes it once from that file and
	// keeps it, or keeps none.
	// Verifies: S1.21.1.
	t.Run("base", func(t *testing.T) {
		start, older := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^")
		fetch := func(commit string) string {
			return `printf '%s\t\tbranch \047main\047 of %s\n' ` + commit + " " + quote(source) + " >.git/FETCH_HEAD"
		}
		c := newCopy()
		record := quote(c.store + ".base")
		p := begin(c)
		if got := run(p, c, `echo "$MANAGER_BASE"; ! cat `+record+` 2>/dev/null && ! (echo `+older+` >`+record+`) 2>/dev/null && `+fetch(older)); got != "exit=0\n"+start+"\n" {
			t.Fatal("start", got)
		}
		if got := run(p, c, `echo "$MANAGER_BASE"; `+fetch(start)); got != "exit=0\n"+start+"\n" {
			t.Fatal("after a rewrite", got)
		}
		p.s.Close()
		if info, err := os.Lstat(c.store + ".base"); err != nil || info.Mode() != 0600 {
			t.Fatal("the record is not private", err)
		}
		head = advance("nine")
		p = begin(c)
		if got := run(p, c, `echo "$MANAGER_BASE"; cat nine`); got != "exit=0\n"+head+"\nnine\n" {
			t.Fatal("after the move", got)
		}
		if got := run(p, c, `echo more >>hello && git commit -qam more && echo new >new && git add new && git diff --name-only "$MANAGER_BASE"`); got != "exit=0\nhello\nnew\n" {
			t.Fatal("diff", got)
		}
		p.s.Close()
		change, err := c.Capture(t.Context())
		if err != nil || change.base != head {
			t.Fatal("capture", err)
		}
		review := c.Bind(tmp, [32]byte{201}).Review("base")
		cleanup, err := review.Stage(t.Context(), change)
		if err != nil {
			t.Fatal(err)
		}
		r := begin(review)
		run(r, review, `printf '%s\t\t\047%s\047 of %s\n' `+start+" "+start+" "+quote(source)+" >.git/FETCH_HEAD")
		if got := run(r, review, `echo "$MANAGER_BASE"; git diff --cached --name-only "$MANAGER_BASE"`); got != "exit=0\n"+head+"\nhello\nnew\n" {
			t.Fatal("review", got)
		}
		r.s.Close()
		cleanup()
		if _, err := os.Lstat(review.store + ".base"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("kept a review copy's record", err)
		}
		// Copies as an earlier build left them: one whose FETCH_HEAD is as
		// Manager fetched it, and one whose FETCH_HEAD a command rewrote.
		earlier := func(setup string) (Config, task) {
			c := newCopy()
			p := begin(c)
			run(p, c, setup)
			p.s.Close()
			if err := os.Remove(c.store + ".base"); err != nil {
				t.Fatal(err)
			}
			return c, begin(c)
		}
		c, p = earlier("true")
		if got := run(p, c, `echo "$MANAGER_BASE"; `+fetch(start)); got != "exit=0\n"+head+"\n" {
			t.Fatal("earlier copy", got)
		}
		if got := run(p, c, `echo "$MANAGER_BASE"`); got != "exit=0\n"+head+"\n" {
			t.Fatal("earlier copy after a rewrite", got)
		}
		p.s.Close()
		c, p = earlier("git commit -q --allow-empty -m mine && " + fetch(`"$(git rev-parse HEAD)"`))
		if got := run(p, c, `test "${MANAGER_BASE-absent}" = absent && `+fetch(head)); got != "exit=0\n" {
			t.Fatal("earlier copy that a command rewrote", got)
		}
		if got := run(p, c, `test "${MANAGER_BASE-absent}" = absent && echo ran`); got != "exit=0\nran\n" {
			t.Fatal("took a later rewrite", got)
		}
		p.s.Close()
	})
}
