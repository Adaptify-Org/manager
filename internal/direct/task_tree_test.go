package direct

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func treeFixture(t *testing.T) *TreeStore {
	t.Helper()
	repo := fixtureRepo(t)
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "private"))
	t.Chdir(repo)
	s, err := OpenTree()
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func putTaskFile(t *testing.T, dir, path, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func taskFile(t *testing.T, dir, path, expected string) {
	t.Helper()
	if data, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(data) != expected {
		t.Fatalf("%s: %q, %v; want %q", path, data, err, expected)
	}
}
func taskMissing(t *testing.T, dir, path string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, path)); !os.IsNotExist(err) {
		t.Fatalf("unexpected %s (%v)", path, err)
	}
}

type taskFixture struct {
	t    *testing.T
	s    *TreeStore
	tree TaskTree
}

func workFixture(t *testing.T) *taskFixture { t.Helper(); return &taskFixture{t: t, s: treeFixture(t)} }
func (f *taskFixture) refresh() {
	f.t.Helper()
	tree, err := f.s.Load()
	if err != nil {
		f.t.Fatal(err)
	}
	f.tree = tree
}
func (f *taskFixture) root(text string, blank bool) string {
	f.t.Helper()
	id, err := f.s.NewRoot(f.t.Context(), text, blank)
	if err != nil {
		f.t.Fatal(err)
	}
	f.refresh()
	return id
}
func (f *taskFixture) edit(id, action, text string) string {
	f.t.Helper()
	next, err := f.s.Edit(f.tree, id, action, text)
	if err != nil {
		f.t.Fatal(err)
	}
	f.refresh()
	return next
}
func (f *taskFixture) work(id string) *TaskLease {
	f.t.Helper()
	l, err := f.s.Work(id, f.tree.Stamp(id))
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}
func (f *taskFixture) dir(id string) string { return f.s.Workspace(f.tree.Node(id)) }
func (f *taskFixture) notes(id string) string {
	return filepath.Join(f.dir(id), f.tree.Node(id).Directory())
}

func TestTaskTreeIsolationAndPromotion(t *testing.T) {
	f := workFixture(t)
	s := f.s
	putTaskFile(t, s.source, "note", "source edit")
	putTaskFile(t, s.source, "unrelated", "not part of any task")
	first := f.root("Improve navigation\n\nSee ./docs/example.md", false)
	child := f.edit(first, "child", "Detach me")
	grand := f.edit(child, "child", "Narrow screens")
	sibling := f.edit(first, "child", "Sibling")
	other := f.root("Benchmarks", false)
	dir := f.dir(first)
	if dir == f.dir(other) || dir != f.dir(grand) {
		t.Fatal("wrong root")
	}
	for _, space := range []string{first, other} {
		taskFile(t, f.dir(space), "note", "before\n")
		taskMissing(t, f.dir(space), "unrelated")
	}
	putTaskFile(t, dir, "note", "from root")
	putTaskFile(t, dir, "new", "child file")
	putTaskFile(t, dir, ".gitignore", "ignored\n")
	putTaskFile(t, dir, "ignored", "do not copy")
	putTaskFile(t, f.notes(child), "evidence.md", "link to proof")
	putTaskFile(t, f.notes(grand), "diagram.txt", "A → B")
	taskFile(t, f.dir(grand), "note", "from root")
	taskFile(t, f.dir(other), "note", "before\n")
	detached, err := s.Promote(t.Context(), f.tree, child, true)
	if err != nil {
		t.Fatal(err)
	}
	f.refresh()
	moved := detached + strings.TrimPrefix(grand, child)
	if f.dir(detached) == dir || f.dir(detached) != f.dir(moved) || f.dir(sibling) != dir || f.tree.Node(detached).Text != "Detach me" || f.tree.Node(child).ID != "" {
		t.Fatal("lost subtree")
	}
	taskFile(t, f.notes(detached), "evidence.md", "link to proof")
	taskFile(t, f.notes(moved), "diagram.txt", "A → B")
	taskFile(t, f.dir(detached), "note", "from root")
	taskFile(t, f.dir(detached), "new", "child file")
	taskMissing(t, f.dir(detached), "ignored")
	taskMissing(t, f.notes(detached), "tasks/sibling")
	taskMissing(t, f.notes(first), "tasks/detach-me")
	putTaskFile(t, f.dir(detached), "note", "detached")
	taskFile(t, dir, "note", "from root")
	fresh, err := s.Promote(t.Context(), f.tree, moved, false)
	if err != nil {
		t.Fatal(err)
	}
	f.refresh()
	taskFile(t, f.dir(fresh), "note", "before\n")
	taskMissing(t, f.dir(fresh), "new")
	taskFile(t, f.notes(fresh), "diagram.txt", "A → B")
	taskFile(t, s.source, "note", "source edit")
	taskFile(t, s.source, "unrelated", "not part of any task")
	taskMissing(t, s.source, ".git/worktrees")
	taskMissing(t, s.source, taskDir)
	for _, key := range f.tree.Roots {
		cmd := exec.Command("/usr/bin/git", "remote")
		cmd.Dir = f.dir(key)
		if out, err := cmd.Output(); err != nil || len(out) > 0 {
			t.Fatal(err, string(out))
		}
	}
}
func TestTaskTreeMarkdownAndBlankRoot(t *testing.T) {
	f := workFixture(t)
	if _, err := f.s.NewRoot(t.Context(), TaskHeadings, true); err == nil {
		t.Fatal("empty headings became a task")
	}
	root := f.root("Research only", true)
	taskMissing(t, f.dir(root), "note")
	taskMissing(t, f.s.dir, "tree.json")
	child := f.edit(root, "child", "# First draft")
	old := f.tree
	putTaskFile(t, f.notes(child), taskEntry, "Direct edit\n\nSee analysis.md")
	putTaskFile(t, f.notes(child), "analysis.md", "Evidence")
	if _, err := f.s.Edit(old, child, "edit", "lost"); err == nil {
		t.Fatal("stale edit")
	}
	f.refresh()
	if f.tree.Node(child).Label() != "Direct edit" || len(f.tree.Nodes) != 2 {
		t.Fatal("did not discover direct edit")
	}
	if _, err := f.s.Edit(f.tree, root, "close", ""); err == nil {
		t.Fatal("closed without decision")
	}
	f.edit(root, "nothing", "")
	if !f.tree.Node(root).Closed || f.tree.Node(child).Closed {
		t.Fatal("closed descendants")
	}
	f.edit(child, "keep", "See analysis.md")
	files, _ := filepath.Glob(filepath.Join(f.notes(child), "takeaway-*.md"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	taskFile(t, f.notes(child), filepath.Base(files[0]), "See analysis.md")
	f.edit(child, "reopen", "")
	putTaskFile(t, f.dir(root), "data.txt", "results")
	moved, err := f.s.Promote(t.Context(), f.tree, child, true)
	if err != nil {
		t.Fatal(err)
	}
	f.refresh()
	taskFile(t, f.dir(moved), "data.txt", "results")
	taskFile(t, f.notes(moved), "analysis.md", "Evidence")
	taskFile(t, f.notes(moved), filepath.Base(files[0]), "See analysis.md")
}
func TestTaskTreeGuardrails(t *testing.T) {
	f := workFixture(t)
	root := f.root("First", false)
	child := f.edit(root, "child", "Child")
	other := f.root("Second", true)
	l := f.work(root)
	parallel := f.work(other)
	parallel.Close()
	if _, err := f.s.Work(child, f.tree.Stamp(child)); err == nil {
		t.Fatal("simultaneous writer")
	}
	if _, err := f.s.Promote(t.Context(), f.tree, child, false); err == nil {
		t.Fatal("detached active workspace")
	}
	l.Close()
	file := filepath.Join(f.notes(child), taskEntry)
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.s.source, "note"), file); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Work(child, f.tree.Stamp(child)); err == nil {
		t.Fatal("followed symlink")
	}
	if _, err := f.s.Promote(t.Context(), f.tree, child, true); err == nil {
		t.Fatal("detached unsafe workspace")
	}
	taskFile(t, f.s.source, "note", "before\n")
	dir := f.dir(root)
	if err := os.Rename(dir, dir+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.s.source, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Work(child, f.tree.Stamp(child)); err == nil {
		t.Fatal("substituted directory")
	}
}
func TestTaskTreeAgentContext(t *testing.T) {
	f := workFixture(t)
	root := f.root("Vision for navigation\nSee docs/how.md", false)
	child := f.edit(root, "child", "Small screen")
	f.edit(root, "child", "sibling-private")
	f.root("another-root-private", true)
	lease := f.work(child)
	defer lease.Close()
	putTaskFile(t, lease.dir, "proof.txt", "do-not-auto-read")
	c, calls := testEngine(t, func(i int, body string) string {
		if !strings.Contains(body, "Small screen") || !strings.Contains(body, "docs/how.md") || !strings.Contains(body, "MANAGER_TASK") || strings.Contains(body, "sibling-private") || strings.Contains(body, "another-root-private") || strings.Contains(body, "do-not-auto-read") {
			t.Error("unexpected context")
		}
		if i == 1 {
			return batch(`test "$(cat "$MANAGER_TASK")" = 'Small screen' && printf '\nSee proof.txt' >> "$MANAGER_TASK" && sub="$(dirname "$MANAGER_TASK")/tasks/narrow" && mkdir -p "$sub" && printf 'Test 42 columns' > "$sub/TASK.md" && printf 'private note' > "$MANAGER_DESK" && printf in-workspace > marker`)
		}
		return doneReply
	})
	c.launch.task = lease
	c.prompt = "Check the narrow layout"
	if err := c.local(t.Context(), lease.dir, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || c.engine.state.Desk != "private note" || c.Context[0].Prompt != c.prompt {
		t.Fatalf("crossed task and chat: %d / %q", calls.Load(), c.engine.state.Desk)
	}
	f.refresh()
	if len(f.tree.Nodes) != 5 || f.tree.Node(child).Text != "Small screen\nSee proof.txt" || f.tree.Node(child+"/tasks/narrow").Parent != child {
		t.Fatal("agent task files missing")
	}
	taskFile(t, lease.dir, "marker", "in-workspace")
	taskMissing(t, f.s.source, "marker")
	block, err := lease.contextBlock()
	if err != nil || !strings.Contains(block, "Test 42 columns") || strings.Contains(block, "private note") {
		t.Fatal(block, err)
	}
	if (options{shell: true, task: lease}).scope() == (options{shell: true}).scope() {
		t.Fatal("shared session scope")
	}
}
func TestTaskTreeGoldfish(t *testing.T) {
	f := workFixture(t)
	root := f.root("parent-private", true)
	child := f.edit(root, "child", "Check concurrency\nSee proof.txt")
	l := f.work(child)
	defer l.Close()
	c, count := testEngine(t, func(i int, body string) string {
		var req struct {
			Messages []struct{ Role, Content string }
			Tools    []any
		}
		if json.Unmarshal([]byte(body), &req) != nil || len(req.Tools) > 0 || len(req.Messages) != 2 || !strings.Contains(body, "Check concurrency") || !strings.Contains(body, "Goldfish") || !strings.Contains(body, "What can race?") {
			t.Errorf("unexpected review %s", body)
		}
		for _, hidden := range []string{"private", "AGENTS.md", "finished", "MANAGER_TASK", "MANAGER_DESK"} {
			if strings.Contains(body, hidden) {
				t.Error("leaked " + hidden)
			}
		}
		return doneReply
	})
	c.launch.task = l
	c.engine.state.Desk = "desk-private"
	c.engine.state.Instructions = "AGENTS.md private"
	c.engine.state.Items = "chat-private"
	chat := &Chat{c: c, Model: c.modelID}
	for i := 0; i < 2; i++ {
		g, err := chat.Goldfish()
		if err != nil {
			t.Fatal(err)
		}
		r, err := g.Review("What can race?")
		if err != nil || count.Load() != int32(i) {
			t.Fatal(err, count.Load())
		}
		reply := g.Reviewer.Ask(t.Context(), r)
		if reply.Err != nil || reply.Text != "finished" {
			t.Fatal(reply)
		}
		if i == 0 {
			if err = g.Keep("What can race?", reply.Text); err != nil {
				t.Fatal(err)
			}
		}
		if i == 1 {
			putTaskFile(t, f.notes(child), taskEntry, "changed")
			if g.Check() == nil || g.Keep("q", "a") == nil {
				t.Fatal("stale scope")
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(f.notes(child), "goldfish-*.md"))
	if len(files) != 1 || count.Load() != 2 || len(c.Context) != 0 {
		t.Fatal(files, count.Load(), len(c.Context))
	}
}

func TestTaskTreeReusedNameDoesNotResumeDetachedChat(t *testing.T) {
	f := workFixture(t)
	root := f.root("Navigation", true)
	child := f.edit(root, "child", "Check keys")
	original := f.work(child)
	before := (options{shell: true, task: original}).scope()
	original.Close()
	prior := f.tree.Stamp(child)
	detached, err := f.s.Promote(t.Context(), f.tree, child, false)
	if err != nil {
		t.Fatal(err)
	}
	f.refresh()
	replacement := f.edit(root, "child", "Check keys")
	if child != replacement {
		t.Fatal("fixture did not reuse path")
	}
	if l, err := f.s.Work(replacement, prior); err == nil {
		l.Close()
		t.Fatal("accepted stale task selection")
	}
	for _, id := range []string{replacement, detached} {
		l := f.work(id)
		if before == (options{shell: true, task: l}).scope() {
			t.Fatal("reused a previous chat")
		}
		l.Close()
	}
	putTaskFile(t, f.notes(replacement), "details.md", "Useful evidence")
	text, index, err := f.s.Document(f.tree.Node(replacement), 0)
	if err != nil || index != 1 || !strings.Contains(text, "Useful evidence") {
		t.Fatal(text, index, err)
	}
	if err = os.Symlink(filepath.Join(f.s.source, "note"), filepath.Join(f.notes(replacement), "outside.md")); err != nil {
		t.Fatal(err)
	}
	text, _, err = f.s.Document(f.tree.Node(replacement), index)
	if err != nil || text != "" {
		t.Fatal("followed symlink", text, err)
	}
	putTaskFile(t, f.notes(detached), taskEntry, "")
	f.refresh()
	if f.tree.Unavailable != 1 || f.tree.Node(replacement).Label() != "Check keys" {
		t.Fatal("a broken root blocked unrelated work")
	}
}

func TestTaskTreeDecisionScope(t *testing.T) {
	f := workFixture(t)
	root := f.root("Goal", true)
	parent := f.edit(root, "child", "Design")
	grand := f.edit(parent, "child", "Details\nNeeds decision: Keep Ctrl-T?\nPrivate working notes")
	if f.tree.Node(root).Waiting != 1 || f.tree.Node(parent).Waiting != 1 {
		t.Fatal("folded branch would hide need")
	}
	block := func(id string) string {
		t.Helper()
		l := f.work(id)
		defer l.Close()
		s, err := l.contextBlock()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := block(root); strings.Contains(got, "Keep Ctrl-T?") || !strings.Contains(got, `"waiting_below":1`) {
		t.Fatal(got)
	}
	if got := block(parent); !strings.Contains(got, "details: Keep Ctrl-T?") || strings.Contains(got, "Private working notes") {
		t.Fatal(got)
	}
	f.edit(grand, "edit", "Details\nDecided: Keep Ctrl-T.")
	if f.tree.Node(root).Waiting != 0 || strings.Contains(block(parent), "needs_decision") {
		t.Fatal("resolved need persisted")
	}
	for _, name := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		f.edit(parent, "child", name+"\nNeeds decision: "+strings.Repeat("q", 250))
	}
	got := block(parent)
	if !strings.Contains(got, `"waiting_below":4`) || strings.Count(got, strings.Repeat("q", 179)) != 3 || !strings.Contains(got, `"partial":true`) {
		t.Fatal(got)
	}
}

func TestTaskTreeReplayOnlyChanges(t *testing.T) {
	f := workFixture(t)
	root := f.root("Partner context sentinel", true)
	child := f.edit(root, "child", "Check keys")
	l := f.work(root)
	defer l.Close()
	c, count := testEngine(t, func(i int, body string) string {
		want := 1
		if i >= 3 {
			want = 2
		}
		if i == 5 {
			want = 3
		}
		if strings.Count(body, "Partner context sentinel") != want {
			t.Errorf("turn %d: unexpected duplicate or missing context", i)
		}
		if strings.Contains(body, "Review shortcut?") != (i >= 3) {
			t.Errorf("turn %d: wrong decision", i)
		}
		return doneReply
	})
	c.launch.task = l
	for i := 1; i <= 5; i++ {
		if i == 3 {
			putTaskFile(t, f.notes(child), taskEntry, "Check keys\nNeeds decision: Review shortcut?")
		}
		if i == 5 {
			putTaskFile(t, f.notes(child), taskEntry, "Check keys\nDecided: Keep it")
		}
		c.prompt = "Continue"
		if err := c.local(t.Context(), l.dir, strings.NewReader(""), io.Discard); err != nil {
			t.Fatal(err)
		}
		if count.Load() != int32(i) {
			t.Fatal("unscheduled model request")
		}
	}
}

func TestTaskTreeRelatedID(t *testing.T) {
	const here = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	const there = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	root := TaskNode{ID: here}
	child := TaskNode{ID: here + "/tasks/this"}
	path := "../../" + there + "/.work/TASK.md"
	if root.RelatedID(path) != there || child.RelatedID("../../"+path) != there || child.RelatedID("../../../../"+there+"/.work/tasks/a/tasks/b/TASK.md") != there+"/tasks/a/tasks/b" {
		t.Fatal("valid root or nested task missing")
	}
	for _, bad := range []string{"../../" + here + "/.work/TASK.md", "./" + path, "../" + path, "https://example.com/" + path, path + "#other", path + "?key", strings.Replace(path, "TASK.md", "tasks/../TASK.md", 1), strings.Replace(path, "TASK.md", "tasks/a%2fb/TASK.md", 1), strings.Replace(path, "/.work/", "/../.work/", 1)} {
		if got := root.RelatedID(bad); got != "" {
			t.Errorf("%q produced %q", bad, got)
		}
	}
	if child.RelatedID(path) != "" {
		t.Error("ignored source depth")
	}
}
