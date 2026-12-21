package direct

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTaskHandoffUnfinishedOnly(t *testing.T) {
	f := workFixture(t)
	root := f.root("Main", true)
	child := f.edit(root, "child", "Finish")
	l := f.work(child)
	l.work = taskHandoff{Turns: 2, Interrupted: true}
	u := &undoLog{stack: []changes{{"a.txt": {}, "b.txt": {}, ".env": {}, "a.key": {}, "../file": {}, strings.Repeat("x", 260): {}}, {"b.txt": {}}}}
	if err := l.finishWork(u); err != nil {
		t.Fatal(err)
	}
	l.Close()
	file := filepath.Join(f.s.dir, l.handoffName())
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	sibling := f.work(root)
	if sibling.priorWork() != nil {
		t.Fatal("handoff escaped the child")
	}
	sibling.Close()
	next := f.work(child)
	if h := next.priorWork(); h == nil || h.Turns != 2 || !h.Interrupted || !slices.Equal(h.Observed, []string{"b.txt", "a.txt"}) {
		t.Fatal(h)
	}
	if err := next.finishWork(nil); err != nil || next.priorWork() == nil {
		t.Fatal("opening an idle chat erased the checkpoint", err)
	}
	next.Close()
	f.edit(child, "nothing", "")
	taskMissing(t, f.s.dir, l.handoffName())
	f.edit(child, "reopen", "")
	done := f.work(child)
	defer done.Close()
	putTaskFile(t, f.notes(child), ".closed", "")
	done.work.Turns = 1
	if err := done.finishWork(u); err != nil || done.priorWork() != nil {
		t.Fatal("completed task has a new handoff", err)
	}
}

func TestTaskHandoffReplacementAndUnsafeFile(t *testing.T) {
	f := workFixture(t)
	root := f.root("Main", true)
	child := f.edit(root, "child", "Child")
	l := f.work(child)
	l.work.Turns = 1
	target := filepath.Join(t.TempDir(), "do-not-read")
	putTaskFile(t, filepath.Dir(target), filepath.Base(target), `{"turns_started":8}`)
	if err := os.Symlink(target, filepath.Join(l.store.dir, l.handoffName())); err != nil {
		t.Fatal(err)
	}
	if h := l.priorWork(); h != nil {
		t.Fatal("followed symlink", h)
	}
	if err := l.finishWork(nil); err != nil {
		t.Fatal(err)
	}
	taskFile(t, filepath.Dir(target), filepath.Base(target), `{"turns_started":8}`)
	dir := f.notes(child)
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	putTaskFile(t, dir, taskEntry, "Child")
	if err := l.finishWork(nil); err == nil {
		t.Fatal("saved against a replacement task")
	}
	l.Close()
	f.refresh()
	replacement := f.work(child)
	defer replacement.Close()
	if replacement.priorWork() != nil {
		t.Fatal("replacement inherited handoff")
	}
}
