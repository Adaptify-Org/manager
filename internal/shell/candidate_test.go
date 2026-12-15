package shell

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"manager/internal/testenv"
)

// Verifies: S1.21.2.
func TestCandidateChecks(t *testing.T) {
	for _, path := range []string{"", "a.go", "../x.go\x00", "$(id).sh\x00", "x/y;.go\x00", "app.ts\x00"} {
		if _, ok := candidateChecks([]byte(path)); ok {
			t.Fatal("unsafe or unsupported", path)
		}
	}
	files := []byte("cmd/x/a.go\x00cmd/x/b.go\x00apps/screen/src/main.ts\x00")
	cmds, ok := candidateChecks(files)
	if !ok || len(cmds) != 2 || !strings.Contains(cmds[1], "pkg=./cmd/x\nset -- ./cmd/x/a_test.go ./cmd/x/b_test.go") {
		t.Fatal(cmds, ok)
	}
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	// Its own subtest, as it needs a nested sandbox.
	t.Run("sandboxed", func(t *testing.T) {
		testenv.NeedSandbox(t)
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		c := Config{store: filepath.Join(dir, "check"), review: true}
		t.Cleanup(func() { dropTemp(c.store + ".dev") })
		for _, sub := range []string{"repo", "home", "tmp"} {
			if err := os.MkdirAll(filepath.Join(c.store+".dev", sub), 0700); err != nil {
				t.Fatal(err)
			}
		}
		_, err = c.transfer(t.Context(), `set -eu
git init -q --template= -b instance
git commit -qm base --allow-empty
echo 'if' >bad.sh
git add bad.sh
`)
		if err != nil {
			t.Fatal(err)
		}
		// Manager's own Git work ends at gitWait. A fixed check runs on, as
		// only the task's time bounds it.
		bound := gitWait
		defer func() { gitWait = bound }()
		gitWait = 200 * time.Millisecond
		if _, err := c.transfer(t.Context(), "sleep 1"); err == nil {
			t.Fatal("Git work ran past gitWait")
		}
		if _, err := c.sandboxed(t.Context(), "sleep 1"); err != nil {
			t.Fatal("a check stopped at gitWait", err)
		}
		gitWait = bound
		cmds, _ = candidateChecks([]byte("bad.sh\x00"))
		if id, status := c.bundle(t.Context(), true, cmds, "passed"); id != "" || status != "checks_failed" {
			t.Fatal(id, status, strings.Join(cmds, ","))
		}
		if files, err := filepath.Glob(filepath.Join(dir, "*.bundle")); err != nil || len(files) != 0 {
			t.Fatal("retained a failed candidate", files, err)
		}
		// Asked for no checks, the same change is stored as a candidate whose
		// checks read not_run.
		id, status := c.bundle(t.Context(), false, nil, NotRun)
		if files, err := filepath.Glob(filepath.Join(dir, "*.bundle")); !gitObject.MatchString(id) || status != "not_run" ||
			err != nil || len(files) != 1 || files[0] != filepath.Join(dir, id+".bundle") {
			t.Fatal(id, status, files, err)
		}
	})
}

// Verifies: S1.21.2.
// A selected failure, even with other passing cases, fails the candidate.
// A file without a companion falls back to the full package.
func TestCandidateGoSelection(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	testenv.NeedSandbox(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := Config{store: filepath.Join(dir, "check"), review: true, Checkout: Checkout{Go: runtime.GOROOT()}}
	t.Cleanup(func() { dropTemp(c.store + ".dev") })
	for _, sub := range []string{"repo", "home", "tmp"} {
		if err := os.MkdirAll(filepath.Join(c.store+".dev", sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	_, err = c.transfer(t.Context(), `set -eu
go mod init example.test/candidate
printf 'package sample\nimport "testing"\nfunc TestGood(t *testing.T) {}\n' >good_test.go
printf 'package sample\nimport "testing"\nfunc TestBad(t *testing.T) { t.Fail() }\n' >bad_test.go
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		files string
		pass  bool
	}{{"good.go\x00", true}, {"good.go\x00bad_test.go\x00", false}, {"other.go\x00", false}} {
		commands, ok := candidateChecks([]byte(tc.files))
		if !ok || len(commands) != 1 {
			t.Fatal("package grouping", commands)
		}
		if _, err := c.transfer(t.Context(), commands[0]); (err == nil) != tc.pass {
			t.Fatal(tc, err)
		}
	}
}

// Verifies: S1.21.2.
// Only a private stored bundle with exactly the header a check writes is
// opened, and only its base ID leaves, never the subject after it. It is
// copied to a new private file outside the Manager home, never through a
// link, and an existing file is left as it was.
func TestCandidateHandover(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	registry := filepath.Join(home, "p-1")
	dir := workspaces(registry)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	commit, base := strings.Repeat("c", 40), strings.Repeat("b", 40)
	stored := filepath.Join(dir, commit+".bundle")
	header := "# v2 git bundle\n-" + base + " private subject\n" + commit + " refs/heads/candidate\n\nPACK"
	store := func(body string, mode os.FileMode) {
		t.Helper()
		if err := os.Remove(stored); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(stored, []byte(body), mode); err != nil || os.Chmod(stored, mode) != nil {
			t.Fatal(err)
		}
	}
	refused := func(id string) {
		t.Helper()
		if h, err := OpenCandidate(registry, id); h != nil || err == nil || err.Error() != "candidate_unavailable" {
			t.Fatal("opened", id, err)
		}
	}
	for _, body := range []string{
		"",
		"PACK",
		strings.Replace(header, "v2", "v3", 1),
		strings.Replace(header, "-"+base, base, 1),
		strings.Replace(header, base+" ", base, 1),
		strings.Replace(header, base, base[:39], 1),
		strings.Replace(header, "refs/heads/candidate", "refs/heads/other", 1),
		strings.Replace(header, commit+" ", strings.Repeat("d", 40)+" ", 1),
		strings.Replace(header, "\n\nPACK", "\nPACK", 1),
		strings.Replace(header, "PACK", "KCAP", 1),
		strings.Replace(header, "\n"+commit, "\n-"+base+" again\n"+commit, 1),
		strings.Replace(header, "\n-"+base+" private subject", "", 1),
		strings.Replace(header, "private subject", strings.Repeat("x", bundleHeader), 1),
	} {
		store(body+"rest", 0600)
		refused(commit)
	}
	store(header+"rest", 0640)
	refused(commit)
	store(header+"rest", 0600)
	for _, id := range []string{"", base[:39], strings.ToUpper(commit), "../" + commit[3:], strings.Repeat("e", 40)} {
		refused(id)
	}
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	refused(commit)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(root, "moved.bundle")
	if err := os.Rename(stored, moved); err != nil || os.Symlink(moved, stored) != nil {
		t.Fatal(err)
	}
	refused(commit)
	if err := os.Remove(stored); err != nil || os.Rename(moved, stored) != nil {
		t.Fatal(err)
	}
	h, err := OpenCandidate(registry, commit)
	if err != nil || h.Base != base {
		t.Fatal(h, err)
	}
	defer h.Close()
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "out")
	existing, link, via := filepath.Join(out, "existing"), filepath.Join(out, "link"), filepath.Join(root, "via")
	if err := os.Mkdir(out, 0700); err != nil || os.WriteFile(existing, []byte("kept"), 0600) != nil ||
		os.Symlink(filepath.Join(out, "target"), link) != nil || os.Symlink(out, via) != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"relative":                           "file_invalid",
		out + "/./new":                       "file_invalid",
		filepath.Join(out, "missing", "new"): "file_invalid",
		filepath.Join(via, "new"):            "file_invalid",
		filepath.Join(home, "new"):           "file_in_manager_home",
		filepath.Join(dir, "new"):            "file_in_manager_home",
		existing:                             "file_exists",
		link:                                 "file_exists",
		out:                                  "file_exists",
	} {
		if n, err := h.Save(path, info); n != 0 || err == nil || err.Error() != want {
			t.Fatal(path, n, err)
		}
	}
	// On a volume that ignores case, another spelling still names the home.
	if n, err := h.Save(filepath.Join(root, "HOME", "new"), info); n != 0 || err == nil {
		t.Fatal("wrote inside the Manager home", n)
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "kept" {
		t.Fatal("changed an existing file", string(data), err)
	}
	if _, err := os.Lstat(filepath.Join(out, "target")); !os.IsNotExist(err) {
		t.Fatal("followed a link", err)
	}
	target := filepath.Join(out, "candidate.bundle")
	n, err := h.Save(target, info)
	data, problem := os.ReadFile(target)
	saved, _ := os.Lstat(target)
	if err != nil || problem != nil || n != int64(len(header+"rest")) || !bytes.Equal(data, []byte(header+"rest")) ||
		saved.Mode() != 0600 {
		t.Fatal(n, err, problem, string(data))
	}
	// A copy that fails part-way leaves no file behind, but a file that took
	// the partial copy's place in the meantime is left alone.
	partial := filepath.Join(out, "partial.bundle")
	failed := &Handover{file: failing{data: []byte(header), step: func() {}}, size: 1 << 20}
	if n, err := failed.Save(partial, info); n != 0 || err == nil || err.Error() != "write_failed" {
		t.Fatal(n, err)
	}
	if _, err := os.Lstat(partial); !os.IsNotExist(err) {
		t.Fatal("kept a partial copy", err)
	}
	aside := filepath.Join(out, "aside.bundle")
	failed.file = failing{data: []byte(header), step: func() {
		if err := os.Rename(partial, aside); err != nil || os.WriteFile(partial, []byte("other"), 0600) != nil {
			t.Error(err)
		}
	}}
	if n, err := failed.Save(partial, info); n != 0 || err == nil || err.Error() != "write_failed" {
		t.Fatal(n, err)
	}
	if data, err := os.ReadFile(partial); err != nil || string(data) != "other" {
		t.Fatal("removed a file it did not create", string(data), err)
	}
	if data, err := os.ReadFile(aside); err != nil || string(data) != header {
		t.Fatal(string(data), err)
	}
}

// failing serves its data once, then runs step and fails, as a disk that
// fills under a copy would.
type failing struct {
	data []byte
	step func()
}

func (f failing) ReadAt(p []byte, off int64) (int, error) {
	if off > 0 {
		f.step()
		return 0, errors.New("read failed")
	}
	return copy(p, f.data), nil
}

func (failing) Close() error { return nil }
