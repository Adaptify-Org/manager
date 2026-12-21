package direct

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

func bindingChat(t *testing.T, f *taskFixture) *Chat {
	t.Helper()
	o := options{shell: true, compact: true, protocol: "openai-chat"}
	s, err := openSession(o.scope(), "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s.lock != nil {
			s.close()
		}
	})
	c := &conversation{session: s, Harness: &harness.Harness{Context: harness.Context{{Prompt: "private earlier question", Answer: "private earlier answer"}}, Boundaries: harness.Boundaries{AllowCompact: true}}, modelID: "fixture", live: true, cwd: f.s.source, interactive: true}
	c.configureSwitch(o, "local", "test-only")
	if err = s.bind(c.Harness, c.bindingBase, "test-only", c.modelID); err != nil {
		t.Fatal(err)
	}
	state := &engineState{Desk: "private working note", Instructions: "stale-project", DeskShown: "private working note"}
	state.Meta = `{"session_id":"original"}`
	c.engine = &engine{protocol: o.protocol, key: "test-only", base: "local", state: state}
	s.saved.Engine = state
	return &Chat{c: c, ID: s.id, Model: c.modelID, Mode: "Live Bash"}
}

func TestTaskBindSession(t *testing.T) {
	f := workFixture(t)
	root := f.root("Bind root", true)
	id := f.edit(root, "child", "Specific target")
	chat := bindingChat(t, f)
	source := chat.c.session
	oldID := source.id
	putTaskFile(t, f.dir(root), "AGENTS.md", "task-specific-project")
	b, err := chat.BindTask(f.s, id, f.tree.Stamp(id))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	newID := b.next.session.id
	scope := b.next.launch.scope()
	if newID == oldID || b.next.session.dir == source.dir || !source.committed || b.next.engine.state.Meta == chat.c.engine.state.Meta || b.next.undo != nil || b.next.messaging != nil {
		t.Fatal("wrong binding or retained grants")
	}
	if _, err = f.s.Work(root, f.tree.Stamp(root)); err == nil {
		t.Fatal("lost root lock")
	}
	source.close()
	source.lock = nil
	err = b.Run(func(ctx context.Context, next *Chat) error {
		if next.TaskLabel != "Specific target" || next.ID != newID || next.Mode != "Live Bash" || next.History()[0].Answer != "private earlier answer" || next.c.engine.state.Desk != "private working note" || next.c.engine.state.DeskShown != "" {
			t.Fatal("lost chat or Desk")
		}
		if got := next.c.engine.state.Instructions; strings.Contains(got, "stale-project") || !strings.Contains(got, "task-specific-project") {
			t.Fatal(got)
		}
		if got := f.s.Workers(f.tree)[root]; got.ID != id || got.Model != "fixture" || got.Window != "window" {
			t.Fatal(got)
		}
		body, err := next.c.launch.task.contextBlock()
		if err != nil || !strings.Contains(body, "Specific target") || !strings.Contains(body, "Bind root") {
			t.Fatal(body, err)
		}
		out, err := next.c.Tools["shell"](ctx, `test "$MANAGER_TASK" = "$PWD/.work/tasks/specific-target/TASK.md" && head -1 "$MANAGER_TASK" > result`)
		if err != nil || !strings.Contains(out, "exit=0") {
			t.Fatal(out, err)
		}
		if err := next.Switch(oldID, false); err == nil {
			t.Fatal("resumed direct chat in task")
		}
		if err := next.Clear(); err != nil {
			t.Fatal(err)
		}
		if err := next.Switch(newID, false); err != nil {
			t.Fatal(err)
		}
		return nil
	}, "window")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.s.Workers(f.tree)) != 0 {
		t.Fatal("stale task lease")
	}
	cwd, _ := os.Getwd()
	if canonical, err := filepath.EvalSymlinks(cwd); err != nil || canonical != f.s.source {
		t.Fatal("launcher directory changed", cwd)
	}
	taskFile(t, f.dir(root), "result", "Specific target")
	taskMissing(t, f.s.source, "result")
	saved, err := openSession("local-shell", "", oldID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer saved.close()
	if saved.saved.Engine.Desk != "private working note" {
		t.Fatal("missing recovery point")
	}
	t.Chdir(f.dir(root))
	resume, err := openSession(scope, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer resume.close()
	if resume.id != newID || resume.saved.Transcript.History[0].Prompt != "private earlier question" {
		t.Fatal("not resumable")
	}
	if err := resume.bind(&harness.Harness{}, "local", "changed-key", "fixture"); err == nil {
		t.Fatal("account substitution")
	}
}

func TestTaskBindGuard(t *testing.T) {
	f := workFixture(t)
	id := f.root("Exact task", true)
	chat := bindingChat(t, f)
	stamp := f.tree.Stamp(id)
	blocked := func() {
		t.Helper()
		if b, err := chat.BindTask(f.s, id, stamp); err == nil {
			b.Close()
			t.Fatal("expected rejection")
		}
	}
	chat.c.live = false
	blocked()
	chat.c.live = true
	chat.c.launch.owner = "actor"
	blocked()
	chat.c.launch.owner = ""
	chat.Queue("pending")
	blocked()
	chat.Next()
	lock := f.work(id)
	blocked()
	lock.Close()
	f.edit(id, "edit", "Changed task")
	blocked()
	stamp = f.tree.Stamp(id)
	f.edit(id, "nothing", "")
	stamp = f.tree.Stamp(id)
	blocked()
	if len(f.s.Workers(f.tree)) != 0 || chat.ID != chat.c.session.id || chat.c.launch.task != nil {
		t.Fatal("changed source on refusal")
	}
}
