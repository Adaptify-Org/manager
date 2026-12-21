package direct

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestTaskWorkers(t *testing.T) {
	f := workFixture(t)
	root := f.root("One", true)
	child := f.edit(root, "child", "Nested")
	f.root("Two", true)
	read := func() map[string]TaskWorker { return f.s.Workers(f.tree) }
	if len(read()) != 0 {
		t.Fatal("idle root")
	}
	l := f.work(child)
	defer l.Close()
	if w, ok := read()[root]; !ok || w.ID != "" {
		t.Fatal("non-chat lock assigned to a task")
	}
	l.ShowWorker("fixture", "WIN")
	l.markWorking('1')
	if w := read(); len(w) != 1 || w[root] != (TaskWorker{ID: child, Model: "fixture", Window: "WIN", Working: true}) {
		t.Fatal(w)
	}
	l.markWorking('0')
	l.ShowWorker("other", "WIN")
	if w := read()[root]; w.Model != "other" || w.Working {
		t.Fatal(w)
	}
	f.tree.Nodes[child].identity += "!"
	if w := read()[root]; w.ID != "" {
		t.Fatal("replaced entry", w)
	}
	f.refresh()
	// Simulate process death followed by a non-reporting owner.
	l.worker.Close()
	l.worker = nil
	l.Close()
	if len(read()) != 0 {
		t.Fatal("phantom owner")
	}
	l = f.work(root)
	defer l.Close()
	if w, ok := read()[root]; !ok || w.ID != "" {
		t.Fatal("stale task", w)
	}
	path := l.dir + ".worker"
	os.Remove(path)
	if err := os.Symlink(l.dir+".lock", path); err != nil {
		t.Fatal(err)
	}
	if w := read()[root]; w.ID != "" {
		t.Fatal("unsafe owner", w)
	}
	l.ShowWorker("fixture", "WIN")
	l.Close()
	taskMissing(t, f.s.dir, root+".worker")
}

func TestTaskRunner(t *testing.T) {
	p, login := runnerFixture(t)
	store, err := OpenTree()
	if err != nil {
		t.Fatal(err)
	}
	l := &TaskLease{store: store}
	account := login("one")
	choice := &runnerChoice{"chatgpt", fingerprint(p.dir, "chatgpt", account)}
	if err = choice.save(p.dir); err != nil {
		t.Fatal(err)
	}
	var here = preferences{dir: "other"}
	var picked runnerChoice
	if err = l.inheritRunner(&here, &picked); err != nil || picked.Protocol != "chatgpt" || picked.Binding != fingerprint(here.dir, "chatgpt", account) {
		t.Fatal(err)
	}
	login("different")
	if err = l.inheritRunner(&here, &runnerChoice{}); err == nil {
		t.Fatal("accepted changed plan account")
	}
	base, token := localGateway()
	p.Trust = "private"
	p.Model = "fixture"
	p.Gateway = fingerprint(p.dir, base, token)
	p.changed = true
	choice = &runnerChoice{"openai-chat", fingerprint(p.dir, "openai-chat", fingerprint(base, token))}
	if choice.save(p.dir) != nil || p.save() != nil {
		t.Fatal("fixture")
	}
	picked = runnerChoice{}
	if err = l.inheritRunner(&here, &picked); err != nil || picked.Protocol != choice.Protocol || here.Trust != "" || here.Model != "fixture" || here.Gateway != fingerprint(here.dir, base, token) {
		t.Fatal(err)
	}
	t.Setenv("KB_API_KEY_OPENAI", "")
	var unavailable runnerChoice
	if err := l.inheritRunner(&preferences{dir: "different"}, &unavailable); err != nil || unavailable.Protocol != "" {
		t.Fatal("pinned an unavailable gateway", err)
	}
	t.Setenv("KB_API_KEY_OPENAI", "changed")
	if l.inheritRunner(&preferences{dir: "different"}, &runnerChoice{}) == nil {
		t.Fatal("accepted changed gateway")
	}
	if l.inheritRunner(&here, &runnerChoice{}) != nil {
		t.Fatal("workspace setting overridden")
	}
}

func TestTaskWorkersParentFocus(t *testing.T) {
	f := workFixture(t)
	root := f.root("Root", true)
	parent := f.edit(root, "child", "Parent")
	first := f.edit(parent, "child", "First")
	f.edit(parent, "child", "Done")
	f.edit(parent+"/tasks/done", "nothing", "")
	f.edit(root, "child", "Other")
	l := f.work(parent)
	defer l.Close()
	l.ShowWorker("fixture", "WIN")
	l.markWorking('1')
	read := func(want string, busy bool) {
		t.Helper()
		rows := f.s.Workers(f.tree)
		got := rows[root]
		if len(rows) != 1 || got.ID != parent || got.Working != busy || got.Focus != want || got.Window != "WIN" || got.Model != "fixture" {
			t.Fatalf("got %+v, want parent with focus %q, busy=%v", rows, want, busy)
		}
	}
	run := func(script string) string {
		t.Helper()
		out, err := l.withFiles(t.Context(), func(ctx context.Context) (string, error) { return localCommandFor(ctx, l.dir, "", script, 4) })
		if err != nil || !strings.HasPrefix(out, "exit=0") {
			t.Fatal(out, err)
		}
		return out
	}
	read("", true)
	run(`echo first > "$MANAGER_FOCUS"`)
	read(first, true)
	run(`test -f "$MANAGER_TASK"`)
	read(first, true)
	f.tree.Nodes[first].identity += "!"
	read("", true)
	f.refresh()
	run(`: > "$MANAGER_FOCUS"`)
	read("", true)
	for _, script := range []string{`echo other`, `echo ../other`, `echo done`, `echo unknown`, `printf 'first\nother'`, `printf '%100s' first`} {
		if !strings.Contains(run(script+` > "$MANAGER_FOCUS"`), "Focus cleared") {
			t.Fatal(script)
		}
		read("", true)
	}
	run(`mkdir -p "$(dirname "$MANAGER_TASK")/tasks/next"; echo Next > "$(dirname "$MANAGER_TASK")/tasks/next/TASK.md"; echo next > "$MANAGER_FOCUS"`)
	f.refresh()
	read(parent+"/tasks/next", true)
	l.markWorking('0')
	read("", false)
	l.markWorking('1')
	read("", true)
	l.Close()
	if len(f.s.Workers(f.tree)) != 0 {
		t.Fatal("worker survived lease")
	}
}
