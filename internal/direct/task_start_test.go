package direct

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"manager/internal/harness"
)

func TestTaskStartBoundary(t *testing.T) {
	for _, o := range []options{{}, {shell: true}, {chatOnly: true}, {plain: true}, {setup: true}, {classic: true}} {
		if !o.personalTask(true) || o.personalTask(false) {
			t.Fatal("wrong interactive scope")
		}
	}
	for _, o := range []options{{ephemeral: true}, {owner: "actor"}, {repo: "copy"}, {task: &TaskLease{}}, {action: "sessions"}, {prompt: "headless"}} {
		if o.personalTask(true) {
			t.Fatal("opened a personal root outside personal chat")
		}
	}
}

func TestTaskStartConcurrent(t *testing.T) {
	store := treeFixture(t)
	type result struct {
		l   *TaskLease
		err error
	}
	const n = 4
	done := make(chan result, n)
	for range n {
		go func() {
			o := options{protocol: "openai-chat", chatOnly: true}
			err := o.beginTask(t.Context(), store, "fixture")
			done <- result{o.task, err}
		}()
	}
	seen := make(map[string]bool)
	for range n {
		r := <-done
		if r.err != nil {
			t.Error(r.err)
			continue
		}
		defer r.l.Close()
		seen[r.l.id] = true
	}
	tree, err := store.Load()
	if err != nil || len(seen) != n || len(tree.Roots) != n || tree.Unavailable != 0 {
		t.Fatal(err, len(seen), len(tree.Roots), tree.Unavailable)
	}
	for id := range seen {
		node := tree.Node(id)
		if !node.ChatOnly || node.Folder || !strings.HasPrefix(node.Label(), "Untitled") {
			t.Fatal(node)
		}
		if l, err := store.Work(id, tree.Stamp(id)); err == nil {
			l.Close()
			t.Fatal("admitted a second writer")
		}
	}
}

func TestTaskStartResume(t *testing.T) {
	f := workFixture(t)
	o := options{protocol: "openai-chat", chatOnly: true}
	if err := o.beginTask(t.Context(), f.s, "fixture"); err != nil {
		t.Fatal(err)
	}
	l := o.task
	restore, err := l.enter()
	if err != nil {
		t.Fatal(err)
	}
	if cwd, _ := os.Getwd(); cwd == f.s.source || cwd != l.dir {
		t.Fatal("wrong checkout", cwd)
	}
	s, err := openSession(o.scope(), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	h := new(harness.Harness)
	if err = s.bind(h, "local", "test-only", "fixture"); err != nil {
		t.Fatal(err)
	}
	s.followTask(o)
	s.saved.Model = "updated-model"
	s.saved.Binding = s.binding("local", "test-only", s.saved.Model)
	if err = s.save(h); err != nil {
		t.Fatal(err)
	}
	s.close()
	l.Close()
	if err = restore(); err != nil {
		t.Fatal(err)
	}
	f.refresh()
	node := f.tree.Node(l.id)
	if !slices.Equal(node.launch.args(false), []string{"--chat-only", "--provider", "openai-chat", "--model", "updated-model"}) {
		t.Fatal(node.launch)
	}
	for _, other := range []options{{shell: true, resume: s.id}, {protocol: "chatgpt", resume: s.id}, {resume: "unknown"}} {
		if err := other.beginTask(t.Context(), f.s, "fixture"); !errors.Is(err, errNoSavedSession) {
			t.Fatal("wrong access", err)
		}
	}
	for _, next := range []options{{latest: true}, {resume: s.id}, {resume: s.id[:8]}} {
		if err = next.beginTask(t.Context(), f.s, "updated-model"); err != nil {
			t.Fatal(err)
		}
		if next.task == nil || next.task.id != node.ID || next.resume != s.id || next.latest {
			t.Fatal("wrong resume")
		}
		next.task.Close()
	}
	f.refresh()
	if len(f.tree.Nodes) != 1 {
		t.Fatal("resume duplicated the task")
	}
}

func TestTaskStartOriginal(t *testing.T) {
	f := workFixture(t)
	chat := bindingChat(t, f)
	c := chat.c
	first := c.session
	if err := first.save(c.Harness); err != nil {
		t.Fatal(err)
	}
	o := c.launch
	l, err := f.s.originalTask(t.Context(), o, c.modelID, first)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if l.file != nil {
			l.Close()
		}
	}()
	id := l.id
	o.task = l
	c.configureSwitch(o, c.bindingBase, c.engine.key)
	first.followTask(o)
	if l.workspace() != f.s.source || o.scope() != "local-shell" || l.launch.Original != first.id {
		t.Fatal("moved an original chat")
	}
	if err = chat.Switch("", true); err != nil {
		t.Fatal(err)
	}
	defer func() { c.session.close(); c.session.lock = nil }()
	fork := c.session.id
	if fork == first.id || l.id != id || l.launch.Original != fork {
		t.Fatal("lost fork")
	}
	if err = chat.Clear(); err != nil {
		t.Fatal(err)
	}
	if l.launch.Original != fork {
		t.Fatal("empty chat replaced history")
	}
	if err = c.session.save(c.Harness); err != nil {
		t.Fatal(err)
	}
	if l.launch.Original != c.session.id {
		t.Fatal("saved chat not selected")
	}
	if err = chat.Switch(first.id, false); err != nil {
		t.Fatal(err)
	}
	if l.id != id || l.launch.Original != first.id {
		t.Fatal("lost original history")
	}
	f.refresh()
	if len(f.tree.Nodes) != 1 || !f.tree.Node(id).Folder {
		t.Fatal("unexpected legacy migration")
	}
	taskFile(t, f.notes(id), taskEntry, "Original folder · "+first.id[:8])
	taskMissing(t, f.s.source, taskDir)
	l.Close()
	l.file = nil
	// Replace the entry at the same path. A stale folder link cannot give it access.
	if err = os.Rename(f.notes(id), filepath.Join(l.dir, "previous")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(f.notes(id), 0700); err != nil {
		t.Fatal(err)
	}
	putTaskFile(t, f.notes(id), taskEntry, "New entry")
	if _, err = f.s.originalTask(t.Context(), o, c.modelID, c.session); !errors.Is(err, errTreeChanged) {
		t.Fatal(err)
	}
}
