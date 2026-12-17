package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"manager/agent"
	"manager/internal/board"
	"manager/runtime"
)

func press(c *center, text string) {
	for _, r := range text {
		c.handle(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
}

func screenText(t *testing.T, c *center, w, h int) string {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(w, h)
	c.draw(s)
	cells, _, _ := s.GetContents()
	var b strings.Builder
	for i, cell := range cells {
		b.WriteString(string(cell.Runes))
		if (i+1)%w == 0 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Verifies: S2.7.2, S1.7.4.
func TestCommandCenter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MANAGER_HOME", home)
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"-p", "native", "compose", "apply", "../../examples/native/compose.yaml"}); err != nil {
		t.Fatal(err)
	}
	o, err := parse([]string{"center"})
	if err != nil || !o.global {
		t.Fatal(err)
	}
	c := &center{options: o}
	c.refresh()
	if len(c.rows) != 2 || c.selected().title != "claude" {
		t.Fatal(c.rows, c.notice)
	}
	team := c.selected().team
	conf := filepath.Join(team.Dir, "connections.yaml")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/native/connections.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.NewReplacer("/absolute/path/to/claude", exe, "/absolute/path/to/codex", exe, "/absolute/path/to/.claude", home, "/absolute/path/to/.codex", home).Replace(string(data))
	if err := os.WriteFile(conf, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	press(c, "\r")
	if !strings.Contains(screenText(t, c, 80, 20), "Slots") {
		t.Fatal("missing actor detail")
	}
	press(c, "bapp\r"+strings.Repeat("a", 64)+"\r")
	if c.client == nil {
		t.Fatal(c.notice)
	}
	press(c, "napi\rFirst?\rnapi\rSecond?\r")
	if len(c.rows) != 2 || c.cursor != 1 {
		t.Fatal(c.rows, c.notice)
	}
	first, second := c.rows[0].id, c.rows[1].id
	press(c, "gT")
	if c.tab != recentTab {
		t.Fatal("previous tab")
	}
	press(c, "gtGl")
	if c.tab != needsTab || c.selected().id != second || !c.detail {
		t.Fatal("next tab and open")
	}
	press(c, "?rya?")
	if c.confirm || c.editor != nil || len(c.view.Needs) != 2 {
		t.Fatal("help must not act on a question")
	}

	peer, err := openBoard(team, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = peer.OperatorNeed(c.address, "", board.Input{Resolve: &first}); err != nil {
		t.Fatal(err)
	}
	c.refresh()
	if !c.detail || c.selected().id != second || c.cursor != 0 {
		t.Fatal("lost selected question")
	}
	press(c, "a[red] giữ nguyên\rr\x1b")
	if !c.detail || c.confirm || len(c.view.Needs) != 2 || c.view.Needs[1].Actor != "@user" {
		t.Fatal(c.view, c.notice)
	}
	for _, width := range []int{45, 95} {
		got := screenText(t, c, width, 18)
		if !strings.Contains(got, "[red] giữ nguyên") || !strings.Contains(got, "r resolve") {
			t.Fatal(got)
		}
	}
	press(c, "ry\t\t")
	if c.tab != recentTab || len(c.rows) != 5 || c.rows[0].tag != "resolved" {
		t.Fatal(c.rows)
	}
	press(c, "/second\r")
	if len(c.rows) != 1 {
		t.Fatal(c.rows)
	}
	press(c, "\x1b\tnapi\rThird?\r\raDraft")
	third := c.selected().id
	if _, err = peer.OperatorNeed(c.address, "", board.Input{Resolve: &third}); err != nil {
		t.Fatal(err)
	}
	text := "Unrelated?"
	if _, err = peer.OperatorNeed(c.address, "api", board.Input{Need: &text}); err != nil {
		t.Fatal(err)
	}
	press(c, "\r")
	if c.editor == nil || !strings.Contains(c.notice, "need_not_found") {
		t.Fatal(c.notice)
	}
	press(c, "\x1b")
	if c.detail || len(c.view.Needs) != 1 || c.selected().title != text {
		t.Fatal(c.rows)
	}
	press(c, "\raDraft")
	if err := os.Remove(conf); err != nil {
		t.Fatal(err)
	}
	press(c, "\r")
	if c.editor == nil || !strings.Contains(c.notice, "Not posted") {
		t.Fatal(c.notice)
	}
	press(c, "\x1b")
	if len(c.rows) != 0 || c.problem == "" {
		t.Fatal("stale data after revocation")
	}
	reg, err := runtime.Read(team.Dir)
	if err != nil || len(reg.Processes) != 0 {
		t.Fatal("unexpected process", err)
	}
}

// Verifies: S2.7.2.
func TestCenterPasteAndResize(t *testing.T) {
	c := &center{rows: []centerRow{{id: "one", title: "Example"}}}
	c.edit("Answer")
	for _, text := range []string{"yes\rry", strings.Repeat("x", 513), "ok"} {
		c.handle(tcell.NewEventPaste(true))
		press(c, text)
		c.handle(tcell.NewEventPaste(false))
	}
	if c.editor.GetText() != "ok" {
		t.Fatal("accepted multiline or oversized paste")
	}
	for _, size := range [][2]int{{38, 11}, {80, 24}, {27, 9}} {
		got := screenText(t, c, size[0], size[1])
		if !strings.Contains(got, "Resize") && !strings.Contains(got, "ok") {
			t.Fatal(got)
		}
	}
}

// Verifies: S2.7.2.
func TestCenterVimNavigation(t *testing.T) {
	for _, width := range []int{38, 90} {
		c := &center{rows: make([]centerRow, 20)}
		for i := range c.rows {
			c.rows[i] = centerRow{id: "row", title: "Actor", body: strings.Repeat("details\n", 25) + "last line"}
		}
		draw := func() string { return screenText(t, c, width, 20) }
		if !strings.Contains(draw(), "? help") {
			t.Fatal("undiscoverable help")
		}
		half := 6
		if width == 38 {
			half = 3
		}
		press(c, "\x04")
		if c.cursor != half {
			t.Fatal("wrong half page", c.cursor)
		}
		press(c, "\x15")
		if c.cursor != 0 {
			t.Fatal("half page up")
		}
		press(c, "G")
		if c.cursor != 19 {
			t.Fatal("last row")
		}
		press(c, "gg5j2k")
		if c.cursor != 3 {
			t.Fatal("counted navigation", c.cursor)
		}
		press(c, "12Gl")
		if c.cursor != 11 || !c.detail {
			t.Fatal("jump to detail")
		}
		press(c, "G")
		if !strings.Contains(draw(), "last line") {
			t.Fatal("last line not visible")
		}
		press(c, "gg2j?")
		if !strings.Contains(draw(), "Shortcuts") {
			t.Fatal("missing help")
		}
		press(c, "Grya/n")
		if small := screenText(t, c, 38, 11); strings.Contains(small, "…") || !strings.Contains(small, "Answer / resolve need") {
			t.Fatal(small)
		}
		if !strings.Contains(draw(), "Help / quit") || c.editor != nil || c.confirm {
			t.Fatal("help leaked keys")
		}
		press(c, "?")
		if c.help || !c.detail || c.scroll != 2 || c.cursor != 11 {
			t.Fatal("help moved underlying selection")
		}
		press(c, "h9\x1bk")
		if c.detail || c.cursor != 10 {
			t.Fatal("cancel count")
		}
		press(c, "/5jggGhkl?qa")
		if c.editor.GetText() != "5jggGhkl?qa" {
			t.Fatal("navigation consumed editor input")
		}
	}
}

func offlineCenter(t *testing.T) *center {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MANAGER_HOME", home)
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	apply := func() {
		if err := Run([]string{"-p", "native", "compose", "apply", "../../examples/native/compose.yaml"}); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	o, _ := parse([]string{"center"})
	c := &center{options: o}
	c.refresh()
	team := c.selected().team
	fake := filepath.Join(home, "claude")
	if err := os.WriteFile(fake, []byte(`#!/bin/sh
if [ "$*" = --version ]; then exit 0; fi
body=$(cat)
case "$body" in
 *'"system":"Be my thinking partner.'*)
   case "$body" in *'including your own'*'Agreement alone is not permission'*'On a clear request, proceed'*) ;; *) exit 10;; esac;;
 *followup*) exit 11;;
esac
case "$body" in
 *followup*) case "$body" in *'Earlier turns'*'offline prompt'*'offline reply'*'Current request:'*'followup'*) ;; *) exit 1;; esac;;
 *'fresh chat'*) case "$body" in *'Earlier turns'*) exit 1;; esac;;
 *'offline prompt'*) ;;
 *) exit 1;;
esac
tools='"mcp__manager__inbox"'
case "$*" in *mcp__manager__board*) tools='"mcp__manager__board",'"$tools";; esac
echo '{"type":"system","subtype":"init","session_id":"01234567-abcd-1234-dead-0123456789ab","tools":['"$tools"']}'
echo '{"type":"result","session_id":"01234567-abcd-1234-dead-0123456789ab","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"offline reply"}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/native/connections.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.NewReplacer("/absolute/path/to/claude", fake, "/absolute/path/to/codex", fake, "/absolute/path/to/.claude", home, "/absolute/path/to/.codex", home).Replace(string(data))
	if err := os.WriteFile(filepath.Join(team.Dir, "connections.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(home, "p-0123456789abcdef")
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "registry.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	c.refresh()
	t.Cleanup(c.closeChats)
	return c
}

func changeCenterTeam(t *testing.T, c *center) {
	t.Helper()
	r, err := c.client.host.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	role := r.Roles["contributor"]
	role.Brief += " Verify the work."
	r.Roles["contributor"] = role
	if _, err := c.client.host.Apply(agent.Compose{Version: 1, Team: r.Team}, &r.Revision); err != nil {
		t.Fatal(err)
	}
}

// Verifies: S2.7.2.
func TestCenterTask(t *testing.T) {
	c := offlineCenter(t)
	team := c.selected().team
	press(c, "it")
	if !c.issues || len(c.rows) != 1 || c.editor != nil {
		t.Fatal("bad project became actionable")
	}
	press(c, "htoffline prompt\r")
	if c.task == nil || c.result() != nil || !strings.Contains(screenText(t, c, 80, 20), "claude") {
		t.Fatal("expected review")
	}
	press(c, "\x1b\rq")
	if c.task != nil {
		t.Fatal("discard")
	}
	run := func() {
		t.Helper()
		press(c, "toffline prompt\ry")
		if c.result() == nil {
			t.Fatal("no request")
		}
		c.task.finish(<-c.result())
		if c.task.reply != "offline reply" {
			t.Fatal(c.task.status, c.task.reply)
		}
		press(c, "h")
	}
	run()
	press(c, "bapp\r"+strings.Repeat("a", 64)+"\r")
	if c.client == nil {
		t.Fatal(c.notice)
	}
	run()
	press(c, "toffline prompt\r")
	changeCenterTeam(t, c)
	press(c, "y")
	if res := <-c.result(); res.Error != "revision_changed" {
		t.Fatal(res.Status, res.Error)
	}
	r, err := runtime.Read(team.Dir)
	if err != nil || len(r.Processes) != 2 || r.Processes[1].Project != "app" {
		t.Fatal("unexpected task history", err)
	}
}

// Verifies: S2.7.3.
func TestCenterPartnerChat(t *testing.T) {
	c := offlineCenter(t)
	team := c.selected().team
	if err := c.initialChat(); err != nil || c.chat == nil || c.chat.key.actor != "claude" {
		t.Fatal("no default partner", err)
	}
	original := c.chat
	for _, size := range [][2]int{{38, 11}, {90, 22}} {
		got := screenText(t, c, size[0], size[1])
		if !strings.Contains(got, "Enter send") || !strings.Contains(got, "claude") {
			t.Fatal(got)
		}
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "offline prompt\rqgg?")
	c.handle(tcell.NewEventPaste(false))
	if original.draft.GetText() != "offline prompt\nqgg?" || original.session != nil || c.chatResult() != nil {
		t.Fatal("paste dispatched or lost", original.draft.GetText())
	}
	send := func(text string) {
		t.Helper()
		press(c, text+"\r")
		if c.chatResult() == nil {
			t.Fatal("not sent", c.chat.failure)
		}
		c.chat.finish(<-c.chatResult())
		if c.chat.failure != "" || !strings.Contains(screenText(t, c, 80, 22), "offline reply") {
			t.Fatal("missing answer", c.chat.failure)
		}
	}
	send("")
	press(c, "followup\x1bhjc")
	if c.chat == nil || c.chat.key.actor != "codex" || c.chat.draft.GetText() != "" || len(c.chat.turns) != 0 {
		t.Fatal("wrong partner or leaked history")
	}
	press(c, "\x1bhkc")
	if c.chat != original || original.draft.GetText() != "followup" {
		t.Fatal("lost draft")
	}
	send("") // the fake checks for both original prompt and answer in the envelope
	press(c, "\x1bhbapp\r"+strings.Repeat("a", 64)+"\rc")
	if c.chat == nil || c.chat == original || c.chat.link == nil {
		t.Fatal("expected separate board chat", c.notice)
	}
	send("fresh chat")
	press(c, "\x1bhhc")
	if c.chat != original {
		t.Fatal("lost chat after board visit")
	}
	press(c, "\x1bNny")
	if c.chat != original || len(c.chat.turns) != 2 {
		t.Fatal("cleared without confirmation")
	}
	press(c, "Ny")
	if c.chat == original || len(c.chat.turns) > 0 {
		t.Fatal("reset failed")
	}
	send("fresh chat")
	r, err := runtime.Read(team.Dir)
	if err != nil || len(r.Processes) != 4 {
		t.Fatal("unexpected process count", err)
	}
	a, b, board, fresh := r.Processes[0], r.Processes[1], r.Processes[2], r.Processes[3]
	if a.SessionID == "" || a.SessionID != b.SessionID || a.SessionID == board.SessionID || a.SessionID == fresh.SessionID || board.Project != "app" || fresh.Project != "" {
		t.Fatal("incorrect chat bindings")
	}
	c.closeChats()
	if sessions, err := openSessions(team.Dir); err != nil || len(sessions) != 0 {
		t.Fatal("leaked session", err)
	}
}

// Verifies: S2.7.3.
func TestCenterChatRefusesStaleBoard(t *testing.T) {
	c := offlineCenter(t)
	press(c, "bapp\r"+strings.Repeat("b", 64)+"\rcoffline prompt")
	if c.chat == nil {
		t.Fatal(c.notice)
	}
	changeCenterTeam(t, c)
	press(c, "\r")
	if c.chatResult() != nil || c.chat.failure != "session_changed" || c.chat.draft.GetText() != "offline prompt" {
		t.Fatal("stale registration", c.chat.failure)
	}
}

// Verifies: S2.7.3.
func TestCenterChatNavigation(t *testing.T) {
	c := offlineCenter(t)
	o, err := parse([]string{"-p", "native", "center", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	c.options = o
	c.refresh()
	if err := c.initialChat(); err != nil || c.chat == nil || c.chat.key.actor != "codex" {
		t.Fatal("wrong explicit partner", err)
	}
	press(c, "draft")
	c.handle(tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModCtrl))
	press(c, "second")
	if c.chat.draft.GetText() != "draft\nsecond" {
		t.Fatal(c.chat.draft.GetText())
	}
	c.chat.run = &centerTask{prompt: "test"}
	c.chat.finish(runtime.TaskResponse{Status: "succeeded", Result: []byte(`"First\n` + strings.Repeat(`more\n`, 50) + `Last"`)})
	draw := func() string { return screenText(t, c, 38, 11) }
	if got := draw(); !strings.Contains(got, "First") || strings.Contains(got, "Last") {
		t.Fatal(got)
	}
	press(c, "\x1bG")
	if got := draw(); !strings.Contains(got, "Last") {
		t.Fatal(got)
	}
	press(c, "ggi")
	press(c, "retry me")
	c.chat.run = &centerTask{prompt: "retry me"}
	c.chat.finish(runtime.TaskResponse{Status: "failed", Error: "interrupted"})
	if got := draw(); !strings.Contains(got, "interrupted") || c.chat.draft.GetText() != "retry me" || len(c.chat.turns) != 1 {
		t.Fatal(got)
	}
}

// Verifies: S2.7.4.
func TestCenterWorkReview(t *testing.T) {
	c := offlineCenter(t)
	if err := c.workBoard(c.selected().team, "claude", "manager"); err == nil {
		t.Fatal("opened work chat without a grant")
	}
	c.openChat()
	ch := c.chat
	ch.key.work = true
	ch.peer = "codex"
	press(c, "\x1bs")
	if !ch.split || !ch.editing || !strings.Contains(screenText(t, c, 80, 20), "allow 1 helper") {
		t.Fatal("missing helper warning")
	}
	press(c, "\x1bs\x1b")
	if ch.split {
		t.Fatal("did not disable helper")
	}
	patch := []byte("diff --git a/test b/test\n+hello\n")
	preview := func() {
		ch.diff = &workDiff{cancel: func() {}}
		screenText(t, c, 38, 11)
		ch.finishDiff(diffResult{patch: patch})
		if got := screenText(t, c, 38, 11); !strings.Contains(got, "+hello") {
			t.Fatal(got)
		}
	}
	preview()
	ch.finishDiff(diffResult{patch: []byte("changed")})
	if ch.diff.saved != "" || ch.diff.patch != nil {
		t.Fatal("exported changed diff")
	}
	preview()
	ch.finishDiff(diffResult{patch: patch})
	got, err := os.ReadFile(ch.diff.saved)
	if err != nil || string(got) != string(patch) {
		t.Fatal("patch mismatch", err)
	}
	if st, err := os.Stat(ch.diff.saved); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("patch is not private", err)
	}
	press(c, "h")
	if ch.diff != nil || c.chat != ch {
		t.Fatal("lost chat after diff")
	}
}
