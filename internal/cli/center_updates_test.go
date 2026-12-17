package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"manager/runtime"
)

// Verifies: S2.7.3, S1.9.3.
func TestCenterModelReload(t *testing.T) {
	c := offlineCenter(t)
	team := c.selected().team
	conf := filepath.Join(team.Dir, "connections.yaml")
	data, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.Replace(string(data), "    model: anthropic/sonnet", `    model: anthropic/sonnet
    engines:
      model:sonnet: {model: anthropic/sonnet, share_runner_access: true}
      model:opus: {model: anthropic/opus, share_runner_access: true}`, 1)
	if err = os.WriteFile(conf, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(os.Getenv("MANAGER_HOME"), "claude")
	client, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(client), "body=$(cat)", `body=$(cat)
case "$body" in *followup*) case "$*" in *"--model opus "*) ;; *) exit 6;; esac;; esac`, 1)
	if err = os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c.openChat()
	press(c, "offline prompt\r")
	if c.chatResult() == nil {
		t.Fatal(c.chat.failure)
	}
	press(c, "Rm")
	if c.reload != nil || c.chat.menu != nil {
		t.Fatal("interrupted running turn")
	}
	c.chat.finish(<-c.chatResult())
	if c.chat.failure != "" {
		t.Fatal(c.chat.failure)
	}
	press(c, "followup\x1bm")
	if got := screenText(t, c, 38, 11); !strings.Contains(got, "anthropic/opus") {
		t.Fatal(got)
	}
	press(c, "j\x1b")
	if c.chat.model.Model != "anthropic/sonnet" {
		t.Fatal("cancel changed model")
	}
	press(c, "mj\r")
	if c.chat.model.Model != "anthropic/opus" || c.chat.draft.GetText() != "followup" || !c.chat.editing {
		t.Fatal("model selection lost draft")
	}
	press(c, "\x1bhjcother partner\x1bhkc\x1bR")
	if len(c.reload) == 0 {
		t.Fatal("missing reload", c.notice)
	}
	c.closeChats()
	next := &center{options: c.options}
	defer next.closeChats()
	if err = next.restoreChats(c.reload); err != nil {
		t.Fatal(err)
	}
	if next.chat.draft.GetText() != "followup" || next.chat.model.Model != "anthropic/opus" || next.chat.editing || next.chat.split || len(next.chat.turns) != 1 {
		t.Fatal("restore lost state")
	}
	press(next, "i\r")
	if next.chatResult() == nil {
		t.Fatal(next.chat.failure)
	}
	next.chat.finish(<-next.chatResult())
	if next.chat.failure != "" {
		t.Fatal(next.chat.failure)
	}
	r, err := runtime.Read(team.Dir)
	if err != nil || len(r.Processes) != 2 {
		t.Fatal(err)
	}
	a, b := r.Processes[0], r.Processes[1]
	if a.SessionID != b.SessionID || a.EngineModel != "anthropic/sonnet" || b.EngineModel != "anthropic/opus" {
		t.Fatal("model or session changed")
	}
	press(next, "\x1bhjc")
	if next.chat.draft.GetText() != "other partner" || len(next.chat.turns) != 0 {
		t.Fatal("mixed partners")
	}
	next.closeChats()
	if err = os.WriteFile(exe, append(client, '\n'), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = next.handoff(); err == nil {
		t.Fatal("allowed reload after profile change")
	}
	stale := &center{options: c.options}
	defer stale.closeChats()
	if stale.restoreChats(c.reload) == nil {
		t.Fatal("moved history onto a changed connection")
	}
}

// Verifies: S2.7.3.
func TestCenterMarkdown(t *testing.T) {
	reply := "## Summary\n\n- **strong** and `literal`\n- [manual](docs/README.md)\n\n> quote\n\n```go\n  **not bold**\n```\n\nName | Value\n---|---\n界 | This is a long table value for wrapping\n"
	ch := &centerChat{key: chatKey{actor: "claude"}, turns: []chatTurn{{Prompt: "**raw prompt**", Reply: reply}}}
	ch.newDraft()
	for _, width := range []int{38, 90} {
		c := &center{chat: ch}
		got := screenText(t, c, width, 38)
		for _, want := range []string{"**raw prompt**", "Summary", "• strong and literal", "manual (docs/README.md)", "│ quote", "│   **not bold**"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q: %s", want, got)
			}
		}
		if strings.Contains(got, "##") || strings.Contains(got, "**strong**") || strings.Contains(got, "```") || (width == 38) != strings.Contains(got, "Value: ") {
			t.Fatal(got)
		}
		bold := false
		for _, l := range ch.lines {
			size := 0
			for _, r := range l.runs {
				size += uniseg.StringWidth(r.text)
				_, _, attr := r.style.Decompose()
				if r.text == "strong" && attr&tcell.AttrBold != 0 {
					bold = true
				}
			}
			if size > width-4 {
				t.Fatal("overflow", size)
			}
		}
		if !bold {
			t.Fatal("bold lost")
		}
	}
}

// Verifies: S2.7.3.
func TestCenterSlashPartners(t *testing.T) {
	c := offlineCenter(t)
	c.openChat()
	first := c.chat
	press(c, "/")
	if got := screenText(t, c, 38, 11); !strings.Contains(got, "/model") || !strings.Contains(got, "/skill") {
		t.Fatal(got)
	}
	press(c, "unknown\r")
	if c.chat.menu == nil || c.chat.run != nil {
		t.Fatal("sent unknown command")
	}
	press(c, "\x1b/model\r")
	if got := screenText(t, c, 90, 18); !strings.Contains(got, "anthropic/sonnet") || !strings.Contains(got, "openai/gpt-") {
		t.Fatal(got)
	}
	press(c, "/gpt\r")
	if c.chat == first || c.chat.key.actor != "codex" || c.selected().title != "codex" || !c.chat.editing {
		t.Fatal("failed to switch", c.notice)
	}
	press(c, "my draft\x1b/claude\r\r")
	if c.chat != first || c.chat.draft.GetText() != "" {
		t.Fatal("crossed chat boundaries")
	}
	press(c, "/gpt\r\r")
	if c.chat.draft.GetText() != "my draft" {
		t.Fatal("lost draft")
	}
	press(c, "\x1bhbapp\r"+strings.Repeat("a", 64)+"\rc")
	before := c.chat
	press(c, "/claude\r\r")
	if c.chat.key.actor != "claude" || c.chat.link == nil || c.chat.key.address != before.key.address || c.actor != "claude" || c.chat == first {
		t.Fatal("lost board", c.notice)
	}
	c.handle(tcell.NewEventPaste(true))
	press(c, "/reload")
	c.handle(tcell.NewEventPaste(false))
	if c.chat.draft.GetText() != "/reload" || c.chat.menu != nil || len(c.reload) != 0 {
		t.Fatal("executed pasted command")
	}
	c.chat.newDraft()
	press(c, "//tmp/file")
	if c.chat.draft.GetText() != "/tmp/file" {
		t.Fatal("lost literal slash")
	}
	r, err := runtime.Read(first.team.Dir)
	if err != nil || len(r.Processes) != 0 {
		t.Fatal("unexpected dispatch", err)
	}
}

// Verifies: S2.7.3, S1.9.2.
func TestCenterDisposableSkill(t *testing.T) {
	c := offlineCenter(t)
	exe := filepath.Join(os.Getenv("MANAGER_HOME"), "claude")
	client, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(client), "body=$(cat)", `body=$(cat)
case "$body" in
 *followup*) case "$body" in *skill_hint*|*"boundary cases"*) exit 7;; esac;;
 *'"skill_hint":"boundary cases"'*) ;;
 *) exit 8;;
esac`, 1)
	if err = os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c.openChat()
	press(c, "/skill review\r")
	if c.chat.skillHint != "review" || c.chat.session != nil {
		t.Fatal("wrong selection")
	}
	press(c, "/skill off\r")
	if c.chat.skillHint != "" {
		t.Fatal("not cleared")
	}
	press(c, "/skill "+strings.Repeat("a", 81)+"\r")
	if c.chat.skillHint != "" || c.chat.menu == nil {
		t.Fatal("accepted long hint")
	}
	press(c, "\x1b/skill boundary cases\r")
	if got := screenText(t, c, 80, 22); !strings.Contains(got, "Next · boundary cases") {
		t.Fatal(got)
	}
	for _, msg := range []string{"offline prompt", "followup"} {
		press(c, msg+"\r")
		if c.chatResult() == nil || c.chat.skillHint != "" {
			t.Fatal("send failed", c.chat.failure)
		}
		c.chat.finish(<-c.chatResult())
		if c.chat.failure != "" {
			t.Fatal("bad envelope", c.chat.failure)
		}
		state, err := c.handoff()
		if err != nil || strings.Contains(string(state), "boundary cases") {
			t.Fatal("hint retained", err)
		}
	}
}

// Verifies: S2.7.3.
func TestCenterRemembersSelection(t *testing.T) {
	c := offlineCenter(t)
	c.openChat()
	first := c.chat
	restart := func() *center {
		o, err := parse([]string{"center"})
		if err != nil || o.action != "center" || !o.global {
			t.Fatal(err, o)
		}
		fresh := &center{options: o}
		fresh.refresh()
		fresh.selectPreferredActor()
		if fresh.chat != nil {
			t.Fatal("dashboard started an Actor chat")
		}
		press(fresh, "p")
		if fresh.chat == nil {
			t.Fatal(fresh.notice)
		}
		t.Cleanup(fresh.closeChats)
		return fresh
	}
	press(c, "hidden draft\x1b/gpt\r\r")
	if c.chat == first {
		t.Fatal(c.notice)
	}
	expected := c.chat.model
	press(c, "/skill not persisted\r")
	pref := filepath.Join(os.Getenv("MANAGER_HOME"), "center.json")
	data, err := os.ReadFile(pref)
	if err != nil || strings.Contains(string(data), "hidden draft") || strings.Contains(string(data), "not persisted") {
		t.Fatal("wrong preference storage", err)
	}
	info, err := os.Stat(pref)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe preference file")
	}
	fresh := restart()
	if fresh.chat.model != expected || fresh.chat.key.actor != "codex" || fresh.chat.session != nil || fresh.chat.draft.GetText() != "" {
		t.Fatal("did not restore last selected partner")
	}
	press(fresh, "/claude\r\x1b")
	if restart().chat.key.actor != "codex" {
		t.Fatal("cancel saved a choice")
	}
	if err = os.WriteFile(pref, []byte(`{"team":"native","actor":"codex","model":"openai/removed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	blocked := restart()
	press(blocked, "offline prompt\r")
	if !blocked.chat.mustChoose || blocked.chat.session != nil || blocked.chat.run != nil {
		t.Fatal("silently fell back")
	}
	press(blocked, "\x1bm\r")
	if blocked.chat.mustChoose || restart().chat.model != expected {
		t.Fatal("repick failed")
	}
}
