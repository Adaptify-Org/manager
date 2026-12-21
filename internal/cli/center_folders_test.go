package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"manager/internal/direct"
)

func TestBoardTerminalJob(t *testing.T) {
	a, p := testTerminal(t)
	paneType(a, "sleep 5")
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	wait := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if p.boardJob() == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("got %q, want %q", p.boardJob(), want)
	}
	wait("foreground job")
	a.input(tcell.NewEventKey(tcell.KeyCtrlC, 0, 0))
	wait("shell in front")
	paneType(a, "exit")
	a.input(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	wait("exited")
}

func TestBoardFoldersBrowse(t *testing.T) {
	app, b := pinFixture(t)
	c := app.partner
	ch, d := c.chat, c.chat.direct
	before, err := b.client.BoardSnapshot(b.address)
	if err != nil {
		t.Fatal(err)
	}
	c.openTasks()
	m := d.taskTab
	m.live.boardResult = <-m.live.pending
	m.live.pending = nil
	app.draw()
	ch.closeTasks()
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("src/sub", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("src/sub/test", nil, 0600); err != nil {
		t.Fatal(err)
	}
	w := &boardEnvironment{root: currentBoardRoot()}
	d.workspace, d.ctx = w, t.Context()
	d.localSessions = []direct.SessionPresence{{ID: d.session.ID, Directory: w.root.dir}, {ID: "second", Directory: w.root.dir, TurnKnown: true, InTurn: true}, {ID: "third", Directory: "/other/project"}}
	ch.draft.SetText("preserve me", true)
	app.draw()
	p, _ := c.panel(80)
	// A click in the passive dock moves keyboard focus but never creates a note.
	app.click(p.right+3, 3)
	if ch.menu == nil || m.browser == nil || m.browser.page != "F" {
		t.Fatal("click did not open folder")
	}
	finish := func() {
		t.Helper()
		if w.pending == nil {
			t.Fatal("no async scan")
		}
		v := <-w.pending
		w.view, w.pending = &v, nil
		app.draw()
	}
	finish()
	click := func(dir string) {
		t.Helper()
		f := m.browser
		i := slices.IndexFunc(f.rows, func(row folderRow) bool { return row.dir == dir })
		if i < 0 {
			t.Fatal(dir, f.rows)
		}
		app.click(p.right+5, 3+i-f.first)
	}
	click("src")
	finish()
	click(filepath.Join("src", "sub"))
	finish()
	if text := screenText(t, c, 80, 22); !strings.Contains(text, "test") || !strings.Contains(text, "Not a Git checkout") {
		t.Fatal(text)
	}
	click("src")
	if len(m.browser.expanded) != 0 {
		t.Fatal("collapse retained descendants")
	}
	app.input(tcell.NewEventKey(tcell.KeyRune, 'i', 0))
	press(c, "nsxytwP")
	if m.editor != nil || m.review != "" || len(m.rows) != 0 || ch.run != nil {
		t.Fatal("folder hotkeys changed a task")
	}
	press(c, "A")
	d.activity.recent = []agentStep{{name: "shell", description: "not an activity label", outcome: "exit 12"}}
	for _, width := range []int{38, 79, 80, 136} {
		text := screenText(t, c, width, 26)
		for _, want := range []string{"Activity · private", "second · in turn", "third · turn unknown", "Last shell · exit 12", "Unlinked"} {
			if !strings.Contains(text, want) {
				t.Fatal(want, text)
			}
		}
		if strings.Contains(text, "not an activity label") {
			t.Fatal("exposed tool details")
		}
	}
	press(c, "C")
	if text := screenText(t, c, 55, 14); !strings.Contains(text, "Changes · unlinked") || !strings.Contains(text, "Not a Git checkout") {
		t.Fatal(text)
	}
	press(c, "\x1b\x1b")
	after, err := b.client.BoardSnapshot(b.address)
	if err != nil || !reflect.DeepEqual(before, after) || ch.menu != nil || !ch.editing || ch.draft.GetText() != "preserve me" || d.session.Pending() != 0 {
		t.Fatal("browse changed chat or Board", err)
	}
}
