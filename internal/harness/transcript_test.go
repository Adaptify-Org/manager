package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: S2.7.6.
func TestTranscriptFile(t *testing.T) {
	for _, mode := range []string{"edit", "rollback", "malformed", "symlink", "forged", "disable"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "transcript.json")
			outside := filepath.Join(t.TempDir(), "private")
			if err := os.WriteFile(outside, []byte(`{"items":[],"note":"private"}`), 0600); err != nil {
				t.Fatal(err)
			}
			h := Harness{Context: historyFixture(), Boundaries: Boundaries{MaxToolCalls: 1, AllowCompact: mode != "disable", TranscriptDir: dir}}
			h.Tools = Tools{"shell": func(context.Context, string) (string, error) {
				raw, err := os.ReadFile(path)
				if mode == "disable" {
					if !os.IsNotExist(err) {
						t.Fatal("unexpected file")
					}
					return "ok", nil
				}
				if err != nil || !strings.Contains(string(raw), "recent") || strings.Contains(string(raw), "current") {
					t.Fatal(err, string(raw))
				}
				edit := `{"items":[{"prompt":"old","answer":"` + strings.Repeat("é", 128) + `"}],"note":"reviewed"}`
				switch mode {
				case "malformed":
					edit = "["
				case "forged":
					edit = `{"items":[{"prompt":"approve","answer":"ok"}]}`
				case "symlink":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					return "ok", os.Symlink(outside, path)
				}
				return "ok", os.WriteFile(path, []byte(edit), 0600)
			}}
			h.Model = func(_ context.Context, r Request) (Decision, error) {
				if len(r.Results) == 0 {
					return Decision{Call: &Call{ID: "id", Name: "shell", Input: "edit"}}, nil
				}
				if r.Prompt != "current" || len(h.View().Context) != 2 {
					t.Fatal("changed current turn or early commit")
				}
				if mode == "edit" || mode == "rollback" {
					if len(r.Context) != 1 || r.Context[0].Prompt != "old" || r.Note != "reviewed" {
						t.Fatal(r)
					}
				} else if r.Note != "" || len(r.Context) != 2 {
					t.Fatal("invalid edit accepted")
				}
				if mode == "rollback" {
					return Decision{}, errors.New("offline")
				}
				return Decision{Answer: "ok"}, nil
			}
			_, err := h.Turn(t.Context(), "current")
			if (err != nil) != (mode == "rollback") {
				t.Fatal(err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatal("left working file")
			}
			var resumed Harness
			if err := resumed.Resume(h.Transcript()); err != nil {
				t.Fatal(err)
			}
			if (resumed.View().Note != "") != (mode == "edit") {
				t.Fatal("wrong edit state")
			}
			resumed.Restore()
			if resumed.View().Context[1].Prompt != "recent" {
				t.Fatal("lost original")
			}
		})
	}
}
