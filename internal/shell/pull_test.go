package shell

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A regular copy moves to the branch's latest commit at the first command
// of a task only when Manager proves it holds nothing the branch lacks:
// its content is its starting commit, or exactly a recorded candidate made
// on that commit that the branch has merged. Its notes, home, temp folder,
// record and output folder stay, and its next capture holds only new work.
// A copy with any other work, a candidate not merged, a change no review
// recorded, a branch that no longer descends from its start, a starting
// commit it cannot confirm, a later command of the same task and a review
// copy all stay. A stop before the swap changes nothing.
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
	// each command it runs is recorded as the tool server records it.
	type task struct {
		s *Session
		r Record
	}
	begin := func(c Config, candidates ...string) task {
		r := c.Record(rand.Text(), time.Now())
		r.Start("codex", "openai/gpt-5")
		s := &Session{}
		s.Record(r)
		s.Pull(candidates)
		t.Cleanup(s.Close)
		return task{s, r}
	}
	run := func(p task, c Config, script string) string {
		t.Helper()
		got, err := p.s.develop(t.Context(), c, script)
		if err != nil {
			t.Fatal(script, err)
		}
		p.r.Shell(script, got, nil)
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
		if names, _ := filepath.Glob(filepath.Join(filepath.Dir(c.store), ".moving-*")); len(names) != 0 {
			t.Fatal("left", names)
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
		candidate, status := c.Check(t.Context(), change)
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
		// A stop or a failure before the swap changes nothing.
		head = advance("five")
		stopped, stop := context.WithCancel(t.Context())
		stop()
		c.Checkout.move(stopped, c.store+".dev", head)
		c.Checkout.move(t.Context(), c.store+".dev", start)
		stays(c, start, repo)
		if names, _ := filepath.Glob(filepath.Join(filepath.Dir(c.store), ".moving-*")); len(names) != 0 {
			t.Fatal("left", names)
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
}
