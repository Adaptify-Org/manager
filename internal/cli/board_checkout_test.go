package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func fixtureCheckout(t *testing.T) func(...string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("no system git")
	}
	t.Setenv("MANAGER_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=test@example.org"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(args, string(out), err)
		}
	}
	git("init", "-q", "-b", "topic")
	return git
}

func TestBoardCheckoutReadOnly(t *testing.T) {
	git := fixtureCheckout(t)
	if err := os.Mkdir("src", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("src/notes here", "before")
	write("outside", "before")
	write(".gitattributes", "src/* filter=example\n")
	git("add", ".")
	git("commit", "-qm", "base")
	write("src/notes here", "after changes")
	git("add", "src/notes here")
	write("src/notes here", "one more")
	write("src/file\nwith newline", "ignored content")
	write("outside", "other directory")
	write(".git/info/exclude", "hidden-file\n")
	write("src/hidden-file", "ignored")
	before, err := os.ReadFile(".git/index")
	if err != nil {
		t.Fatal(err)
	}
	repo := currentBoardRoot().dir
	// Both a repository-defined filter and a monitor can otherwise execute on status.
	git("config", "filter.example.clean", "touch CALLED; cat")
	git("config", "core.fsmonitor", "touch CALLED")
	git("config", "core.worktree", t.TempDir())
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	t.Chdir("src")
	v := currentBoardRoot().inspect(t.Context(), []string{"."})
	want := []pathChange{{"MM", "notes here"}, {"??", "file\nwith newline"}}
	if v.problem != "" || v.branch != "topic" || !reflect.DeepEqual(v.changes, want) || v.total != 2 {
		t.Fatalf("unexpected view %+v", v)
	}
	after, err := os.ReadFile(filepath.Join(repo, ".git/index"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("index changed", err)
	}
	for _, name := range []string{"CALLED", "../CALLED", "../.git/index.lock"} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
}

func TestBoardCheckoutWorktree(t *testing.T) {
	git := fixtureCheckout(t)
	git("commit", "-qm", "base", "--allow-empty")
	dir := filepath.Join(t.TempDir(), "new tree")
	git("worktree", "add", "-q", "-b", "feature/other", dir)
	t.Chdir(dir)
	r := currentBoardRoot()
	if err := os.WriteFile("data", nil, 0600); err != nil {
		t.Fatal(err)
	}
	v := r.inspect(t.Context(), nil)
	if !v.linked || v.branch != "feature/other" || v.total != 1 || v.changes[0].path != "data" {
		t.Fatalf("linked %+v", v)
	}
	git("checkout", "-q", "--detach")
	if v = r.inspect(t.Context(), nil); !v.linked || len(v.branch) != len("detached 12345678") || v.branch[:9] != "detached " {
		t.Fatalf("detached %+v", v)
	}
	if err := os.WriteFile(".git", []byte("gitdir: /not/a/checkout"), 0600); err != nil {
		t.Fatal(err)
	}
	if v = r.inspect(t.Context(), []string{"."}); v.problem != "Git unavailable" || len(v.tree["."].entries) != 1 {
		t.Fatalf("invalid pointer %+v", v)
	}
}

func TestBoardFolderLimits(t *testing.T) {
	t.Setenv("MANAGER_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	if err := os.Mkdir("empty", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), "link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(".private", 0700); err != nil {
		t.Fatal(err)
	}
	r := currentBoardRoot()
	v := r.inspect(t.Context(), []string{".", "empty", "link", "..", ".private"})
	if v.problem != "Not a Git checkout" || len(v.tree["."].entries) != 2 || v.tree["empty"].unavailable {
		t.Fatal(v)
	}
	for _, name := range []string{"link", "..", ".private"} {
		if !v.tree[name].unavailable {
			t.Fatal("unsafe traversal", name)
		}
	}
	t.Chdir(t.TempDir())
	if got := r.inspect(t.Context(), []string{"."}); got.tree != nil {
		t.Fatal("followed changed directory")
	}
	t.Setenv("HOME", currentBoardRoot().dir)
	if got := currentBoardRoot().inspect(t.Context(), []string{"."}); got.tree != nil {
		t.Fatal("browsed home folder")
	}
}

func TestBoardChangedPaths(t *testing.T) {
	v := checkoutView{problem: "unknown"}
	v.parseStatus("# branch.head test\x00? src/../x\x00", "src/")
	if v.problem == "" {
		t.Fatal("accepted escape")
	}
	v.parseStatus("# branch.head test\x00u UU N... a b c d 1 2 3 src/conflict\x00? src/test with  spaces\x00? src/nested/\x00", "src/")
	if !slices.Equal(v.changes, []pathChange{{"UU", "conflict"}, {"??", "test with  spaces"}, {"??", "nested"}}) {
		t.Fatal(v)
	}
}
