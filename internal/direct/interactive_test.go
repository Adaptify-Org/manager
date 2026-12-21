package direct

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestSteeringAtToolBoundary(t *testing.T) {
	c, count := testEngine(t, func(i int, body string) string {
		if i == 1 {
			return batch("inspect")
		}
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Error(err)
		}
		last := req.Messages[len(req.Messages)-1]
		if last.Role != "user" || last.Content != "actually, only inspect" || strings.Contains(body, "take this back") {
			t.Errorf("wrong delivery: %+v", last)
		}
		return doneReply
	})
	chat := &Chat{c: c}
	c.Tools = harness.Tools{"shell": func(_ context.Context, s string) (string, error) {
		if chat.Steer("actually, only inspect") {
			t.Fatal("steering interrupted a tool")
		}
		chat.Queue("take this back")
		if chat.TakeBack() != "take this back" {
			t.Fatal("wrong withdrawal")
		}
		return "exit=0", nil
	}}
	var pickedUp []string
	report := func(u Update) {
		if u.FollowUp != "" {
			pickedUp = append(pickedUp, u.FollowUp)
		}
	}
	if _, err := chat.Submit(t.Context(), "investigate", report); err != nil || count.Load() != 2 || chat.Pending() != 0 || !strings.Contains(c.Context[0].Prompt, "actually, only inspect") {
		t.Fatal(err, count.Load(), chat.Pending())
	}
	if len(pickedUp) != 1 || pickedUp[0] != "actually, only inspect" {
		t.Fatalf("unexpected follow-up events: %q", pickedUp)
	}
	if s := c.usage(); !strings.Contains(s, "2 model calls") || !strings.Contains(s, "1/2 calls reported") || !strings.Contains(s, "Uncached: unknown") {
		t.Fatal(s)
	}
}

// Verifies: S2.7.6.
func TestLiveInputs(t *testing.T) {
	cwd := t.TempDir()
	outside := t.TempDir()
	write := func(name, text string) {
		path := filepath.Join(cwd, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".agents/skills/check/SKILL.md", "---\nname: check\ndescription: >\n  Verify this\n  project.\n---\nManual body")
	write(".manager/skills/private/SKILL.md", "---\nname: hidden\ndisable-model-invocation: true\n---\nManual skill")
	write("feature/file.go", "package example")
	if err := os.Symlink(outside, filepath.Join(cwd, "outside")); err != nil {
		t.Fatal(err)
	}
	skills := discoverSkills(cwd)
	catalog := skillCatalog(skills)
	if len(skills) != 2 || !strings.Contains(catalog, "Verify this project.") || strings.Contains(catalog, "hidden") || strings.Contains(catalog, "Manual body") {
		t.Fatal(catalog, skills)
	}
	b, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZsAAAAASUVORK5CYII=")
	write("screen.png", string(b))
	c, count := testEngine(t, func(i int, body string) string {
		if !strings.Contains(body, "data:image/png;base64,") || !strings.Contains(body, "image_url") {
			t.Error("missing PNG")
		}
		return doneReply
	})
	c.live = true
	c.cwd = cwd
	c.skills = skills
	chat := &Chat{c: c}
	if v := chat.Complete("feature/fi"); len(v) != 1 || v[0] != "feature/file.go" {
		t.Fatal(v)
	}
	if len(chat.Complete("outside/")) > 0 || len(chat.Complete("../")) > 0 {
		t.Fatal("escaped root")
	}
	if _, err := chat.Submit(t.Context(), "describe @image:../secret", nil); err == nil || count.Load() > 0 {
		t.Fatal("unexpected image")
	}
	if _, err := chat.Submit(t.Context(), "describe @image:screen.png", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Submit(t.Context(), "followup", nil); err != nil {
		t.Fatal(err)
	}
	if s := c.usage(); !strings.Contains(s, "Input: 752 tokens") || !strings.Contains(s, "Cached: 240 tokens") || !strings.Contains(s, "Uncached: 512 tokens") {
		t.Fatal(s)
	}
	if view, err := chat.Inspect("/context"); err != nil || !strings.Contains(view, "[image]") || strings.Contains(view, "base64") {
		t.Fatal(view, err)
	}
	if _, err := chat.PrepareSkill("hidden"); err != nil {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6.
func TestLiveUndo(t *testing.T) {
	for _, git := range []bool{false, true} {
		cwd := t.TempDir()
		if git {
			cwd = fixtureRepo(t)
		}
		write := func(name, text string) {
			if err := os.WriteFile(filepath.Join(cwd, name), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		check := func(name, text string) {
			if got, err := os.ReadFile(filepath.Join(cwd, name)); err != nil || string(got) != text {
				t.Fatal(name, string(got), err)
			}
		}
		write("note", "dirty start")
		write("removed", "old")
		write(".env", "ignored")
		write("empty", "")
		u := new(undoLog)
		chat := Chat{c: &conversation{cwd: cwd, undo: u}}
		u.wrap(cwd, func() (string, error) {
			write("note", "after")
			write("created", "file")
			write(".env", "changed")
			write("empty", "filled")
			return "", os.Remove(filepath.Join(cwd, "removed"))
		})
		u.wrap(cwd, func() (string, error) { write("note", "final"); return "", nil })
		u.finish()
		plan, err := chat.Undo(false)
		if err != nil || !strings.Contains(plan, "created") || strings.Contains(plan, ".env") {
			t.Fatal(plan, err)
		}
		write("note", "later")
		if _, err := chat.Undo(true); err == nil {
			t.Fatal("overwrote later work")
		}
		check("note", "later")
		check("created", "file")
		write("note", "final")
		if _, err := chat.Undo(true); err != nil {
			t.Fatal(err)
		}
		check("note", "dirty start")
		check("removed", "old")
		check("empty", "")
		check(".env", "changed")
		if _, err := os.Stat(filepath.Join(cwd, "created")); !os.IsNotExist(err) {
			t.Fatal("new file retained")
		}
	}
}

// Verifies: S2.7.6.
func TestVerbatimExcerpt(t *testing.T) {
	c, _ := testEngine(t, func(i int, body string) string {
		if i == 1 || i == 3 {
			return batch("inspect")
		}
		if i == 4 && (!strings.Contains(body, "[excerpt]") || strings.Contains(body, "outdated")) {
			t.Error("excerpt rejected")
		}
		return doneReply
	})
	turn := 0
	c.Tools = harness.Tools{"shell": func(_ context.Context, s string) (string, error) {
		turn++
		if turn == 1 {
			return "outdated\nkeep this label", nil
		}
		path := filepath.Join(c.Boundaries.TranscriptDir, "transcript.json")
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return "exit=0", os.WriteFile(path, []byte(strings.Replace(string(b), `outdated\nkeep this label`, `keep this label`, 1)), 0600)
	}}
	for _, s := range []string{"first", "second"} {
		if _, err := c.submitEngine(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(c.engine.state.Original, "outdated") {
		t.Fatal("lost original")
	}
}

// Verifies: S2.7.6.
func TestInspectionDuringSubmit(t *testing.T) {
	c, requests := testEngine(t, func(i int, _ string) string {
		if i == 2 {
			return batch("inspect")
		}
		return doneReply
	})
	chat := &Chat{c: c}
	if _, err := chat.Submit(t.Context(), "first question", func(Update) {}); err != nil {
		t.Fatal(err)
	}
	before := chat.Inspection()
	started := make(chan struct{})
	release := make(chan struct{})
	c.Tools = harness.Tools{"shell": func(ctx context.Context, _ string) (string, error) {
		close(started)
		select {
		case <-release:
			return "exit=0", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	done := make(chan error, 1)
	go func() {
		finished := false
		_, err := chat.Submit(t.Context(), "second question", func(u Update) {
			if u.ToolDone {
				finished = true
			}
		})
		if !finished {
			t.Error("missing tool completion")
		}
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("did not start tool: %v", err)
	}
	for _, cmd := range []string{"/usage", "/context", "/context full"} {
		got, err := before.Read(cmd)
		if err != nil || strings.Contains(got, "second question") || cmd != "/usage" && !strings.Contains(got, "first question") {
			t.Error(got, err)
		}
	}
	if _, err := before.Read("/context restore"); err == nil || requests.Load() != 2 {
		t.Error("inspection was not read-only")
	}
	close(release)
	if err := <-done; err != nil || requests.Load() != 3 {
		t.Fatal(err, requests.Load())
	}
	if got, err := before.Read("/context"); err != nil || strings.Contains(got, "second question") {
		t.Fatal("snapshot mutated")
	}
}

// Verifies: S2.7.6.
func TestSteerInterruptsOnlyActiveRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	c, count := testEngine(t, func(i int, body string) string {
		switch i {
		case 1:
			return batch("once")
		case 2:
			close(started)
			<-release
			return batch("stale")
		case 3:
			if strings.Count(body, "change course") != 1 || !strings.Contains(body, "tool-result-marker") || strings.Count(body, "queued earlier") != 1 || strings.Index(body, "queued earlier") > strings.Index(body, "change course") {
				t.Error("lost correction or tool result")
			}
		default:
			t.Error("unexpected extra request")
		}
		return doneReply
	})
	defer close(release)
	ch := &Chat{c: c}
	calls := 0
	c.Tools = harness.Tools{"shell": func(_ context.Context, s string) (string, error) {
		calls++
		if s != "once" {
			t.Error("stale tool")
		}
		return "exit=0\ntool-result-marker", nil
	}}
	finished := make(chan error, 1)
	go func() { _, err := ch.Submit(t.Context(), "investigate", func(Update) {}); finished <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not start")
	}
	ch.Queue("queued earlier")
	if !ch.Steer("change course") {
		t.Fatal("no active request")
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still waiting for stale response")
	}
	if calls != 1 || count.Load() != 3 || ch.Pending() != 0 || len(c.Context) != 1 || strings.Count(c.Context[0].Prompt, "change course") != 1 {
		t.Fatal("steering replayed work or lost input")
	}
}

// Verifies: S2.7.6. Cancellation takes precedence over an urgent correction.
func TestSteerCancel(t *testing.T) {
	c, count := testEngine(t, func(i int, body string) string { return doneReply })
	ch := &Chat{c: c}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if ch.Steer("before request") {
		t.Fatal("no request yet")
	}
	var got []string
	_, err := ch.Submit(ctx, "original", func(u Update) {
		if u.FollowUp != "" {
			got = append(got, u.FollowUp)
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(got) != 1 || got[0] != "before request" || len(c.Context) != 0 || count.Load() != 0 || ch.Pending() != 0 {
		t.Fatalf("cancel: err=%v input=%q calls=%d", err, got, count.Load())
	}
	if ch.Steer("after cancel") || ch.TakeBack() != "after cancel" {
		t.Fatal("stale request after cancellation")
	}
}

// Verifies: S2.7.6. Only a shell's own first line supplies an exit code.
func TestToolCompletionMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		exit         int
		timeout      bool
	}{
		{"shell", "exit=7\nprivate output\nexit=0", 7, false},
		{"shell", "exit=0\ntimeout=10s", 0, false},
		{"shell", "command timed out\nexit=7", -1, true},
		{"shell", "timeout=30s\nprivate", -1, true},
		{"shell", "exit=bogus\nexit=5", -1, false},
		{"terminal", "exit=5\nprivate", -1, false},
	} {
		u := toolCompletion(tc.name, tc.output)
		if !u.ToolDone || u.Text != "" || u.Activity != "" || u.TimedOut != tc.timeout || (u.ShellExit == nil) != (tc.exit == -1) || u.ShellExit != nil && *u.ShellExit != tc.exit {
			t.Fatalf("%s: %+v", tc.name, u)
		}
	}
}
