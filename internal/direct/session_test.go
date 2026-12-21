package direct

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestSessionBoundaries(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	t.Setenv("MANAGER_HOME", home)
	s, err := openSession("", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	saved := harness.Transcript{History: harness.Context{{Prompt: "old", Answer: "reply", Results: []harness.Result{{Call: harness.Call{ID: "id", Name: "shell", Input: "cat note"}, Output: "label"}}}, {Prompt: "new", Answer: "ok"}}, Hidden: 1, Note: "assistant note", Last: harness.Tokens{Input: 333}}
	h := new(harness.Harness)
	if err := h.Resume(saved); err != nil {
		t.Fatal(err)
	}
	if err := s.bind(h, "endpoint", "fixture-secret", "luna"); err != nil {
		t.Fatal(err)
	}
	if err := s.save(h); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dir, "session.json")
	if b, err := os.ReadFile(path); err != nil || strings.Contains(string(b), "fixture-secret") || strings.Contains(string(b), "endpoint") {
		t.Fatal("leaked provider config")
	}
	if _, err := openSession("", "", "", true); err == nil {
		t.Fatal("concurrent writer")
	}
	s.close()
	if _, err := openSession("repo", "main", "", true); err == nil {
		t.Fatal("wrong workspace")
	}
	s, err = openSession("", "", s.id[:8], false)
	if err != nil {
		t.Fatal(err)
	}
	h = new(harness.Harness)
	for _, conf := range [][3]string{{"wrong", "fixture-secret", "luna"}, {"endpoint", "wrong", "luna"}, {"endpoint", "fixture-secret", "wrong"}} {
		if s.bind(h, conf[0], conf[1], conf[2]) == nil || len(h.Context) != 0 {
			t.Fatal("resumed across connections")
		}
	}
	if err := s.bind(h, "endpoint", "fixture-secret", "luna"); err != nil || h.LastInput().Input != 333 || h.View().Note != "assistant note" || len(h.View().Context) != 1 || len(h.Tools) != 0 {
		t.Fatal(err, h)
	}
	h.Restore()
	if h.View().Context[0].Results[0].Output != "label" {
		t.Fatal("lost tool results")
	}
	s.close()
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := openSession("", "", "", true); err == nil {
		t.Fatal("unsafe transcript permissions")
	}
}

// Verifies: S2.7.6.
func TestResumeDevelopment(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	source := fixtureRepo(t)
	for i := range 2 {
		s, err := openSession(source, "main", "", i > 0)
		if err != nil {
			t.Fatal(err)
		}
		c := conversation{Harness: new(harness.Harness), session: s, prompt: "work"}
		if err := s.bind(c.Harness, "endpoint", "fixture-key", "model"); err != nil {
			t.Fatal(err)
		}
		c.Model = func(_ context.Context, r harness.Request) (harness.Decision, error) {
			if len(r.Context) != i {
				t.Fatal("lost transcript")
			}
			if len(r.Results) == 0 {
				script := "cat note"
				if i == 0 {
					script = "echo retained >note; cat note"
				}
				return harness.Decision{Call: &harness.Call{ID: "id", Name: "shell", Input: script}}, nil
			}
			if r.Results[0].Output != "exit=0\nretained\n" {
				t.Fatal(r.Results)
			}
			return harness.Decision{Answer: "ok"}, nil
		}
		if err := c.develop(t.Context(), source, "main", filepath.Join(t.TempDir(), "change"), strings.NewReader(""), io.Discard); err != nil {
			t.Fatal(err)
		}
		s.close()
	}
}
