package volume

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func inspectEntries(t *testing.T, v Storage, q Query) listing {
	t.Helper()
	data, err := v.Inspect(t.Context(), "/workspace", q)
	var got listing
	if err != nil || json.Unmarshal([]byte(data), &got) != nil || strings.Contains(data, v.Root) ||
		strings.Contains(data, "unlisted") || strings.Contains(data, "private text") {
		t.Fatalf("unsafe or failed inspection: %v %s", err, data)
	}
	return got
}

// Verifies: F1.18.
func TestWorkspaceScope(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(os.Mkdir(root+"/src", 0700))
	check(os.WriteFile(root+"/src/main.go", []byte("first\nprivate text\n"), 0600))
	check(os.WriteFile(root+"/src/unlisted", []byte("private text"), 0600))
	check(os.Symlink(root+"/src/unlisted", root+"/link"))
	check(os.WriteFile(root+"/big", make([]byte, 65537), 0600))
	check(os.WriteFile(root+"/more", []byte(strings.Repeat("literal.*\n", 112)), 0600))
	v := Storage{Root: root, Files: []string{"src/main.go", "src/main.go", "link", "big", "more"}}
	q := Query{Action: "list", Path: "/workspace"}
	got := inspectEntries(t, v, q)
	if !slices.Equal(got.Entries, []entry{{Path: "/workspace/more", Kind: "file"}, {Path: "/workspace/src", Kind: "directory"}}) || got.Skipped != 2 {
		t.Fatal(got)
	}
	q = Query{Action: "search", Path: "/workspace/src", Query: "private text"}
	got = inspectEntries(t, v, q)
	if !slices.Equal(got.Entries, []entry{{Path: "/workspace/src/main.go", Line: 2}}) {
		t.Fatal(got)
	}
	q.Query = ".*"
	if got = inspectEntries(t, v, q); len(got.Entries) != 0 {
		t.Fatal("search must be literal and scoped")
	}
	q.Path = "/workspace/more"
	if got = inspectEntries(t, v, q); len(got.Entries) != maxEntries || !got.Truncated {
		t.Fatal("unbounded search")
	}
	for _, bad := range []Query{
		{"list", "/workspace/src/unlisted", ""}, {"list", "/workspace/src/..", ""},
		{"list", "/workspace/src2", ""}, {"list", "/workspace/.git", ""}, {"list", "/other", ""},
		{"search", "/workspace", ""}, {"search", "/workspace", "a\nb"},
		{"search", "/workspace", strings.Repeat("a", 257)}, {"git_status", "/workspace", "HEAD"},
		{"git_status", "/workspace", ""}, {"write", "/workspace", ""},
	} {
		if _, err := v.Inspect(t.Context(), "/workspace", bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// Verifies: F1.18.
func TestWorkspaceGit(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=fixture", "-c", "user.email=test@example.invalid"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "PATH=/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("code.go", "private text")
	write("clean", "initial")
	write("unlisted", "private text")
	git("add", "--", "code.go", "clean", "unlisted")
	git("commit", "-qm", "start")
	write("code.go", "staged")
	git("add", "--", "code.go")
	write("code.go", "unstaged")
	write("new", "pending")
	write("unlisted", "other")
	v := Storage{Root: root, Files: []string{"code.go", "new", "clean", "never-existed"}}
	t.Setenv("GIT_DIR", root+"/unusable")
	q := Query{Action: "git_status", Path: "/workspace"}
	got := inspectEntries(t, v, q)
	if got.Skipped != 1 || !slices.Equal(got.Entries, []entry{
		{Path: "/workspace/clean", Index: "clean", Worktree: "clean"},
		{Path: "/workspace/code.go", Index: "modified", Worktree: "modified"},
		{Path: "/workspace/new", Index: "clean", Worktree: "untracked"},
	}) {
		t.Fatal(got)
	}
	q.Path = "/workspace/code.go"
	if got = inspectEntries(t, v, q); len(got.Entries) != 1 || got.Entries[0].Index != "modified" {
		t.Fatal(got)
	}
}
