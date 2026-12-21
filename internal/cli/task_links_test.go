package cli

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

const (
	linkHere    = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	linkThere   = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	linkChild   = linkHere + "/tasks/nav"
	linkMissing = "CCCCCCCCCCCCCCCCCCCCCCCCCC"
)

func linkTree() direct.TaskTree {
	return direct.TaskTree{Roots: []string{linkHere, linkThere}, Nodes: map[string]*direct.TaskNode{
		linkHere:  {ID: linkHere, Text: "Navigation\n\n[Maybe](../../" + linkThere + "/.work/TASK.md)", Children: []string{linkChild}},
		linkChild: {ID: linkChild, Parent: linkHere, Text: "Find related work"},
		linkThere: {ID: linkThere, Text: "Build tasks\n\n[back](../../" + linkHere + "/.work/TASK.md)"},
	}}
}

func TestWorkOutlineLinks(t *testing.T) {
	tree := linkTree()
	source := tree.Nodes[linkHere]
	path := "../../" + linkThere + "/.work/TASK.md"
	absent := "../../" + linkMissing + "/.work/TASK.md"
	source.Text += "\n[Duplicate](" + path + ")\n\n![image](" + absent + ")\n\n`[code](" + absent + ")`\n\n```\n[example](" + absent + ")\n```\n\n" + absent
	v := newWorkOutline(nil, tree, linkHere)
	if len(v.rows) != 5 || v.rows[2].link != linkThere || v.rows[4].link != linkHere {
		t.Fatal(v.rows)
	}
	v.move(2)
	if v.preview().Label() != "Build tasks" || v.selected() != linkHere {
		t.Fatal(v.preview())
	}
	v.accept(outlineSnapshot{tree: tree})
	if v.link() != linkThere {
		t.Fatal("lost shortcut on scan")
	}
	for _, r := range "aepcmw" {
		if v.key(t.Context(), tcell.NewEventKey(tcell.KeyRune, r, 0)) || v.mode != "" || v.editor != nil || v.selected() != linkHere || v.link() != linkThere {
			t.Fatalf("shortcut accepted %c", r)
		}
	}
	v.folded[linkThere] = true
	v.openSelected()
	if v.selected() != linkThere || v.origin.ID != linkHere || v.folded[linkThere] || v.mode != "" {
		t.Fatal("opened instead of revealing link")
	}
	v.key(t.Context(), tcell.NewEventKey(tcell.KeyBackspace2, 0, 0))
	if v.origin.ID != "" || v.selected() != linkHere || v.link() != "" {
		t.Fatal("failed to return")
	}
	v.move(2)
	missing := linkTree()
	delete(missing.Nodes, linkThere)
	missing.Roots = []string{linkHere}
	v.accept(outlineSnapshot{tree: missing})
	v.openSelected()
	if v.preview().ID != "" || v.mode != "" || !strings.Contains(v.notice, "unavailable") {
		t.Fatal("missing link activated")
	}
	missing.Nodes[linkHere].Text = "No links"
	v.accept(outlineSnapshot{tree: missing})
	if v.selected() != "" {
		t.Fatal("link disappearance retargeted selection")
	}
}

func TestWorkOutlineFocusAndLink(t *testing.T) {
	a, s := testApp(t)
	ch := a.partner.chat
	o := newWorkOutline(nil, linkTree(), linkHere)
	ch.direct.outline = o
	ch.direct.session.TaskLabel = "Navigation"
	ch.draft.SetText("not sent", true)
	o.workers = map[string]direct.TaskWorker{linkHere: {ID: linkHere, Model: "fixture", Working: true, Focus: linkChild}}
	for _, width := range []int{78, 108, 139, 220} {
		s.SetSize(width, 24)
		a.draw()
		out := screenText(t, a.partner, width, 24)
		for _, marker := range []string{"busy · here", "by parent", "Working on: Find", "↗ Build", "not sent"} {
			if !strings.Contains(out, marker) {
				t.Fatalf("%d missing %q: %s", width, marker, out)
			}
		}
		if strings.Count(out, "here") != 1 || strings.Count(out, "by parent") != 1 {
			t.Fatal(out)
		}
	}
	key := func(k tcell.Key) {
		if a.input(tcell.NewEventKey(k, 0, 0)) {
			t.Fatal("unexpected exit")
		}
	}
	key(tcell.KeyCtrlT)
	key(tcell.KeyDown)
	if got := screenText(t, a.partner, 220, 24); !strings.Contains(got, "By parent · fixture") || !strings.Contains(got, "From: Navigation") {
		t.Fatal(got)
	}
	key(tcell.KeyDown)
	key(tcell.KeyEnter)
	if o.review != "" || o.selected() != linkThere || o.active != linkHere || o.target != "" {
		t.Fatal("jump switched chat")
	}
	key(tcell.KeyEscape)
	if o.selected() != linkHere || o.focus || ch.draft.GetText() != "not sent" {
		t.Fatal("lost origin or draft")
	}
	o.workers[linkHere] = direct.TaskWorker{ID: linkHere, Model: "fixture"}
	if out := screenText(t, a.partner, 220, 24); strings.Contains(out, "by parent") || strings.Contains(out, "Working on:") || strings.Contains(out, "busy · here") {
		t.Fatal(out)
	}
}
