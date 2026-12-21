package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"manager/internal/direct"
	"manager/runtime"
)

func pinFixture(t *testing.T) (*terminalApp, *center) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MANAGER_HOME", home)
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"-p", "fixture", "compose", "apply", "../../examples/swarm/compose.yaml"}); err != nil {
		t.Fatal(err)
	}
	team, err := selectPartnerTeam("fixture")
	if err != nil {
		t.Fatal(err)
	}
	shared := &center{}
	if err := shared.connect(team.Project, "steward", "work", "shared"); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"First outcome", "Second outcome"} {
		if _, err := shared.client.PublishWork(shared.address, ".", title); err != nil {
			t.Fatal(err)
		}
	}
	if err := Run([]string{"-p", "fixture", "board", "steward", "work", "shared", "pin"}); err != nil {
		t.Fatal(err)
	}
	app, _ := testApp(t)
	d := app.partner.chat.direct
	d.board = app.dashboard
	d.session.ID = "1111111111111111"
	d.localSessions = []direct.SessionPresence{{ID: d.session.ID}, {ID: "second"}, {ID: "other-folder"}, {ID: "fourth"}, {ID: "fifth"}}
	return app, shared
}

func TestDirectoryBoard(t *testing.T) {
	app, b := pinFixture(t)
	c := app.partner
	ch := c.chat
	d := ch.direct
	ch.turns = []chatTurn{{Prompt: "My local request", Reply: "do not copy"}}
	c.openTasks()
	m := ch.menu.tasks
	if m.live.pending == nil || d.board.client != nil || d.team != nil || d.link != nil || d.actorLease != nil {
		t.Fatal("wrong selection or implicit grant")
	}
	m.live.boardResult = <-m.live.pending
	m.live.pending = nil
	// Inspect only the Board, not the chat column next to it.
	var screen strings.Builder
	m.drawOverview(ch, func(_ int, _ tcell.Style, text string) { screen.WriteString(text + "\n") }, tcell.StyleDefault, tcell.StyleDefault, 44, 21)
	if got := screen.String(); strings.Contains(got, "My local request") || !strings.Contains(got, "2 open · 0 claimed") || strings.Contains(got, "do not copy") || !strings.Contains(got, "First outcome") || !strings.Contains(got, "Second outcome") {
		t.Fatal(got)
	}
	if got := screenText(t, c, 80, 23); !strings.Contains(got, "5 open chats") || strings.Contains(got, "other-folder") {
		t.Fatal(got)
	}
	press(c, "j\r")
	if m.work == nil || m.work.ref.Goal != m.live.view.Goals[1].GoalID || ch.run != nil {
		t.Fatal("cannot open second outcome directly", m.notice)
	}
	press(c, "\x1bnKeep private\r")
	app.draw()
	press(c, "jdexy")
	if m.shared.Goal == "" || m.editor != nil || len(m.rows) != 1 || m.rows[0].State != "Idea" {
		t.Fatal("shared row edited card", m.rows)
	}
	press(c, "\r")
	if m.work == nil || m.work.ref.Goal != m.live.view.Goals[0].GoalID {
		t.Fatal("wrong selection", m.notice)
	}
	press(c, "\x1b")
	app.draw()
	y := -1
	for row, target := range m.hits {
		if target.work.Goal == m.live.view.Goals[1].GoalID {
			y = row
			break
		}
	}
	if y < 0 {
		t.Fatal("no selectable shared row")
	}
	pane, _ := c.panel(80)
	app.click(pane.right+5, y)
	if m.work == nil || m.work.ref.Goal != m.live.view.Goals[1].GoalID {
		t.Fatal("click did not open the displayed outcome")
	}
	v, err := b.client.BoardSnapshot(b.address)
	if err != nil || len(v.Goals) != 2 || len(v.Notes) != 0 || len(v.Needs) != 0 || len(v.Claims) != 0 {
		t.Fatal("reading changed shared state", v, err)
	}
	r, err := runtime.Read(b.client.team.Dir)
	if err != nil || len(r.Processes) != 0 {
		t.Fatal("reading started an Actor", err)
	}
	if paths, err := filepath.Glob(filepath.Join(b.client.team.Dir, "inbox-*.json")); err != nil || len(paths) != 0 {
		t.Fatal("passive view created an inbox", paths, err)
	}
}

func TestDirectoryBoardBoundaries(t *testing.T) {
	app, b := pinFixture(t)
	d := app.partner.chat.direct
	path, err := pinPath()
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	d.loadDirectoryBoard()
	if d.selectedBoard().client == nil {
		t.Fatal("no pinned Board")
	}
	if err := d.board.connect(b.client.team, "edda", "other", "shared"); err != nil {
		t.Fatal(err)
	}
	if d.selectedBoard() != d.board {
		t.Fatal("overrode an explicit selection")
	}
	d.board = &center{integrated: true}
	d.actorLease = &runtime.Harness{}
	if d.selectedBoard().client != nil {
		t.Fatal("overrode pinned Actor")
	}
	d.actorLease = nil
	d.session.ID = "ephemeral"
	d.loadDirectoryBoard()
	if d.selectedBoard().client != nil {
		t.Fatal("ephemeral inherited selection")
	}
	d.session.ID = "1111111111111111"
	d.session.Mode = "Private Git copy"
	d.loadDirectoryBoard()
	if d.selectedBoard().client != nil {
		t.Fatal("private workspace inherited selection")
	}
	d.session.Mode = "Chat only"
	t.Run("other directory", func(t *testing.T) {
		t.Chdir(t.TempDir())
		d.loadDirectoryBoard()
		if d.selectedBoard().client != nil {
			t.Fatal("crossed launch directories")
		}
	})
	d.loadDirectoryBoard()
	if d.selectedBoard().client == nil {
		t.Fatal("lost pin")
	}
	dir := b.client.team.Dir
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"-p", "fixture", "compose", "apply", "../../examples/swarm/compose.yaml"}); err != nil {
		t.Fatal(err)
	}
	d.loadDirectoryBoard()
	if d.selectedBoard().client != nil || d.selectedBoard().problem == "" {
		t.Fatal("same name and revision silently replaced registration")
	}
	if err := Run([]string{"board", "unpin"}); err != nil {
		t.Fatal(err)
	}
	d.loadDirectoryBoard()
	if d.directoryBoard != nil {
		t.Fatal("unpin did not remove the selection")
	}
}
