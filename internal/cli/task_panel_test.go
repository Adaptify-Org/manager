package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func panelFixture() direct.TaskTree {
	return direct.TaskTree{Roots: []string{"r"}, Nodes: map[string]*direct.TaskNode{
		"r": {ID: "r", Text: "Improve workspace isolation", Children: []string{"a", "b", "c", "d"}},
		"a": {ID: "a", Parent: "r", Text: "Understand existing workspace mechanisms"},
		"b": {ID: "b", Parent: "r", Text: "Implement workspace ownership", Children: []string{"e", "f"}},
		"c": {ID: "c", Parent: "r", Text: "Handle concurrent writers"},
		"d": {ID: "d", Parent: "r", Text: "Verify isolation"},
		"e": {ID: "e", Parent: "b", Text: "Handle directory renaming"},
		"f": {ID: "f", Parent: "b", Text: "Prevent accidental chat inheritance"},
	}}
}

func TestWorkOutlineLayout(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(139, 24)
	ch := a.partner.chat
	o := newWorkOutline(nil, panelFixture(), "r")
	ch.direct.outline = o
	ch.direct.session.TaskLabel = o.tree.Node(o.active).Label()
	ch.draft.SetText("not sent", true)
	a.draw()
	text := screenText(t, a.partner, 139, 24)
	for i, want := range []string{"▼ Improve workspace isolation", "  ├── Understand existing workspace mechanisms", "  ▼ Implement workspace ownership", "  │   ├── Handle directory renaming", "  │   └── Prevent accidental chat inheritance", "  ├── Handle concurrent writers", "  └── Verify isolation"} {
		if !strings.HasPrefix(strings.Split(text, "\n")[2+i], "│ "+want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "not sent") {
		t.Fatal("chat hidden")
	}
	a.input(tcell.NewEventMouse(4, 4, tcell.Button1, 0))
	a.draw()
	if !o.focus || o.selected() != "b" || !o.folded["b"] || len(o.rows) != 5 {
		t.Fatal("wrong folded branch")
	}
	a.input(tcell.NewEventKey(tcell.KeyRight, 0, 0))
	a.draw()
	if len(o.rows) != 7 || o.folded["b"] {
		t.Fatal("could not expand")
	}
	a.input(tcell.NewEventPaste(true))
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	a.input(tcell.NewEventPaste(false))
	if ch.draft.GetText() != "not sent" || o.target != "" {
		t.Fatal("tree consumed paste as command")
	}
	s.SetSize(60, 16)
	a.input(tcell.NewEventResize(60, 16))
	a.draw()
	if o.focus || strings.Contains(screenText(t, a.partner, 60, 16), "▼ Improve") || ch.draft.GetText() != "not sent" {
		t.Fatal("narrow mode lost draft or focus")
	}
}
func TestWorkOutlineSwitchGuards(t *testing.T) {
	a, _ := testApp(t)
	ch := a.partner.chat
	d := ch.direct
	o := newWorkOutline(nil, panelFixture(), "r")
	d.outline = o
	key := func(k tcell.Key) bool { return a.input(tcell.NewEventKey(k, 0, 0)) }
	key(tcell.KeyCtrlT)
	key(tcell.KeyDown)
	blocked := func() {
		t.Helper()
		if key(tcell.KeyEnter) || o.target != "" || o.notice == "" {
			t.Fatal("unprotected switch")
		}
	}
	ch.draft.SetText("keep", true)
	blocked()
	if ch.draft.GetText() != "keep" {
		t.Fatal("unsent text lost")
	}
	ch.draft.SetText("", true)
	ch.run = &centerTask{prompt: "in flight"}
	blocked()
	ch.run = nil
	d.batch.parts = []string{"queued"}
	blocked()
	d.batch.parts = nil
	a.dock.tabs = []*paneShell{{}}
	blocked()
	a.dock.tabs = nil
	ch.inspect = &signatureView{clearChat: true}
	if handled, quit := a.outlineInput(tcell.NewEventKey(tcell.KeyEnter, 0, 0)); handled || quit {
		t.Fatal("hijacked review")
	}
	ch.inspect = nil
	key(tcell.KeyCtrlT)
	if key(tcell.KeyEnter) || o.review != o.tree.Stamp("a") || o.target != "" {
		t.Fatal("switch before confirmation")
	}
	key(tcell.KeyEscape)
	if o.focus || o.review != "" || o.target != "" || o.active != "r" {
		t.Fatal("cancelled session switch")
	}
	key(tcell.KeyCtrlT)
	key(tcell.KeyEnter)
	if !a.input(tcell.NewEventKey(tcell.KeyRune, 'y', 0)) || o.target != o.tree.Stamp("a") {
		t.Fatal("clean switch not requested")
	}
	old := o.target
	changed := panelFixture()
	delete(changed.Nodes, "a")
	changed.Nodes["r"].Children = []string{"b", "c", "d"}
	if changed.FindStamp(old) != "" {
		t.Fatal("stale selection retargeted")
	}
	o.target = ""
	o.accept(outlineSnapshot{tree: changed})
	if o.selected() != o.active || o.notice == "" || key(tcell.KeyEnter) || o.target != "" {
		t.Fatal("deletion selected another row")
	}
}
func TestWorkOutlineRefreshKeepsCursor(t *testing.T) {
	o := newWorkOutline(nil, panelFixture(), "r")
	o.navigate("Down")
	o.navigate("Down")
	o.navigate("Left")
	next := panelFixture()
	next.Nodes["a"].Children = []string{"new"}
	next.Nodes["new"] = &direct.TaskNode{ID: "new", Parent: "a", Text: "Earlier item"}
	next.Nodes["b"].Waiting = 1
	next.Nodes["f"].Decision = "What about copies?"
	next.Nodes["f"].Waiting = 1
	o.accept(outlineSnapshot{tree: next})
	if o.selected() != "b" || !o.folded["b"] || o.cursor != 3 {
		t.Fatal("refresh reset selection")
	}
	a, _ := testApp(t)
	a.partner.chat.direct.outline = o
	if view := screenText(t, a.partner, 120, 23); !strings.Contains(view, "▶ ? Implement workspace ownership") || strings.Contains(view, "What about copies?") {
		t.Fatal(view)
	}
}

func TestWorkOutlineDirectChat(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "private"))
	a, s := testApp(t)
	s.SetSize(116, 24)
	ch := a.partner.chat
	d := ch.direct
	d.session.ID = "ephemeral"
	d.attachTaskTree()
	if d.outline != nil {
		t.Fatal("ephemeral chat opened private tree")
	}
	d.session.ID = "personal"
	d.session.Mode = "Private Git copy"
	d.attachTaskTree()
	if d.outline != nil {
		t.Fatal("private copy opened unrelated tree")
	}
	d.session.Mode = "Live Bash"
	d.attachTaskTree()
	o := d.outline
	if o == nil {
		t.Fatal("no tree")
	}
	o.accept(<-o.pending)
	if a.partner.workWidth(116) != 0 {
		t.Fatal("empty tree obscured chat")
	}
	id, err := o.store.NewRoot(t.Context(), "Example", true)
	if err != nil {
		t.Fatal(err)
	}
	o.scan()
	o.accept(<-o.pending)
	ch.draft.SetText("Unsent", true)
	a.draw()
	if text := screenText(t, a.partner, 116, 24); !strings.Contains(text, "│ • Example") || !strings.Contains(text, "Live Bash") || !strings.Contains(text, "Unsent") || strings.Contains(text, "/tasks · Example") {
		t.Fatal(text)
	}
	if o.active != "" || d.session.TaskLabel != "" || d.session.ID != "personal" {
		t.Fatal("bound a chat by browsing")
	}
	key := func(k tcell.Key) bool { return a.input(tcell.NewEventKey(k, 0, 0)) }
	key(tcell.KeyCtrlT)
	if key(tcell.KeyEnter) || o.visit || ch.draft.GetText() != "Unsent" {
		t.Fatal("lost draft")
	}
	ch.draft.SetText("", true)
	if key(tcell.KeyEnter) || o.review != o.tree.Stamp(id) || o.visit {
		t.Fatal("visit without access confirmation")
	}
	if !a.input(tcell.NewEventKey(tcell.KeyRune, 'y', 0)) || !o.visit || o.target != o.tree.Stamp(id) {
		t.Fatal("wrong direct visit")
	}
	o.visit = false
	o.target = ""
	o.accept(outlineSnapshot{tree: panelFixture()})
	o.accept(outlineSnapshot{tree: panelFixture()})
	if key(tcell.KeyEnter) || o.visit || o.selected() != "" {
		t.Fatal("deleted selection opened another task")
	}
	key(tcell.KeyDown)
	if o.selected() != "r" {
		t.Fatal("explicit selection failed")
	}
	key(tcell.KeyEscape)
	ch.openCommands()
	ch.menu.query = "tasks"
	cmds := ch.commands()
	if len(cmds) != 1 || cmds[0].name != "tasks" || a.partner.workWidth(116) == 0 {
		t.Fatal(cmds)
	}
	ch.menu.query = "board"
	if ch.commands()[0].name != "board" {
		t.Fatal("Board unavailable")
	}
}

func TestWorkOutlineThreePanels(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	d := ch.direct
	o := newWorkOutline(nil, panelFixture(), "r")
	d.outline = o
	d.session.TaskLabel = o.tree.Node("r").Label()
	for _, w := range []int{108, 116, 132, 232} {
		s.SetSize(w, 24)
		a.draw()
		text := screenText(t, a.partner, w, 24)
		p, ok := a.partner.panel(w)
		if !ok || p.left != workspaceInset+a.partner.workWidth(w) || p.chatWidth < 38 || p.panelWidth < 34 || p.right+p.panelWidth != w-workspaceInset || !strings.Contains(text, "here") || !strings.Contains(text, "Agent") || !strings.Contains(text, "/tasks · Improve") {
			t.Fatalf("%d %+v\n%s", w, p, text)
		}
	}
	mouse := func(x, y int) bool { return a.input(tcell.NewEventMouse(x, y, tcell.Button1, 0)) }
	if mouse(12, 3) || o.review != "" && o.review != o.tree.Stamp("a") {
		t.Fatal("wrong mouse target")
	}
	if text := screenText(t, a.partner, 232, 24); !strings.Contains(text, "Open Live Bash") || !strings.Contains(text, "/tasks · Improve") || o.active != "r" || o.target != "" {
		t.Fatal(text)
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	a.draw()
	if o.focus || o.review != "" || !d.panelOpen {
		t.Fatal("cancel lost panel or binding")
	}
	mouse(12, 3)
	next := panelFixture()
	next.Nodes["a"].Text = "Changed"
	o.accept(outlineSnapshot{tree: next})
	if a.input(tcell.NewEventKey(tcell.KeyRune, 'y', 0)) || o.target != "" || o.review != "" {
		t.Fatal("late approval acted on modified task")
	}
	mouse(12, 3)
	a.draw()
	p, _ := a.partner.panel(232)
	if mouse(p.right+1, 22) || o.target != "" {
		t.Fatal("drag confirmed access")
	}
	a.input(tcell.NewEventMouse(p.right+1, 22, tcell.ButtonNone, 0))
	if !mouse(p.right+1, 22) || o.target != next.Stamp("a") {
		t.Fatal("mouse open did not select task")
	}
}

func TestWorkOutlineInspectorAndWorker(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(154, 27)
	ch := a.partner.chat
	o := newWorkOutline(nil, panelFixture(), "")
	ch.direct.outline = o
	o.workers = map[string]direct.TaskWorker{"r": {ID: "r", Model: "fixture-worker", Working: true, Window: "123456789012%2"}}
	ch.openInspector()
	a.draw()
	if !ch.direct.panelOpen || a.partner.workWidth(154) == 0 {
		t.Fatal("inspector displaced nav")
	}
	a.input(tcell.NewEventKey(tcell.KeyCtrlT, 0, 0))
	a.draw()
	text := screenText(t, a.partner, 154, 27)
	for _, want := range []string{"Direct · no task", "Working · fixture-worker", "Window · 123456789012", "Task preview"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s:\n%s", want, text)
		}
	}
	if a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0)) || o.review != "" || !strings.Contains(o.notice, "Already open") {
		t.Fatal("tried to duplicate writer")
	}
	a.input(tcell.NewEventKey(tcell.KeyEscape, 0, 0))
	a.partner.toggleInspector()
	a.draw()
	if ch.direct.panelOpen || a.partner.workWidth(154) == 0 {
		t.Fatal("Hide ignored or removed tree")
	}
}

func TestWorkOutlineSharedWriter(t *testing.T) {
	a, s := testApp(t)
	s.SetSize(154, 27)
	ch := a.partner.chat
	root := "space"
	child := "space/tasks/sub"
	tree := direct.TaskTree{Roots: []string{root}, Nodes: map[string]*direct.TaskNode{
		root: {ID: root, Text: "Same checkout", Children: []string{child}}, child: {ID: child, Parent: root, Text: "Nested"},
	}}
	o := newWorkOutline(nil, tree, root)
	ch.direct.outline = o
	o.window.session = "chat-ABCDEFGHIJKL"
	o.workers = map[string]direct.TaskWorker{root: {ID: root, Model: "fixture", Working: true}}
	key := func(k tcell.Key) bool { return a.input(tcell.NewEventKey(k, 0, 0)) }
	ch.run = &centerTask{prompt: "busy"}
	key(tcell.KeyCtrlT)
	key(tcell.KeyDown)
	if key(tcell.KeyEnter) || o.review != "" || o.target != "" || !strings.Contains(o.notice, "Finish") {
		t.Fatal("leased twice")
	}
	ch.run = nil
	key(tcell.KeyEnter)
	if o.review == "" || !strings.Contains(screenText(t, a.partner, 154, 27), "shared checkout") {
		t.Fatal("missing handoff review")
	}
	ch.draft.SetText("preserve", true)
	if a.input(tcell.NewEventKey(tcell.KeyRune, 'y', 0)) || o.target != "" || ch.draft.GetText() != "preserve" {
		t.Fatal("lost late draft")
	}
	ch.draft.SetText("", true)
	key(tcell.KeyEnter)
	if !a.input(tcell.NewEventKey(tcell.KeyRune, 'y', 0)) || o.target != tree.Stamp(child) || o.visit {
		t.Fatal("wrong handoff")
	}
	o = newWorkOutline(nil, tree, "")
	ch.direct.outline = o
	o.workers = map[string]direct.TaskWorker{root: {ID: child, Model: "fixture", Working: true}}
	key(tcell.KeyCtrlT)
	key(tcell.KeyEnter)
	if o.target != "" || o.review != "" || !strings.Contains(o.notice, "Nested") {
		t.Fatal("failed to identify sibling owning root")
	}
}
