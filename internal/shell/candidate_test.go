package shell

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
	if !ok || len(cmds) != 2 || cmds[1] != "go test -count=1 ./cmd/x" {
		t.Fatal(cmds, ok)
	}
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := Config{store: filepath.Join(dir, "check"), review: true}
	for _, sub := range []string{"repo", "home", "tmp"} {
		if err := os.MkdirAll(filepath.Join(c.store+".dev", sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	_, err = c.transfer(t.Context(), `set -eu
git init -q --template= -b runner
git commit -qm base --allow-empty
echo 'if' >bad.sh
git add bad.sh
`)
	if err != nil {
		t.Fatal(err)
	}
	cmds, _ = candidateChecks([]byte("bad.sh\x00"))
	if id, status := c.bundle(t.Context(), cmds); id != "" || status != "checks_failed" {
		t.Fatal(id, status, strings.Join(cmds, ","))
	}
	if files, err := filepath.Glob(filepath.Join(dir, "*.bundle")); err != nil || len(files) != 0 {
		t.Fatal("retained a failed candidate", files, err)
	}
}
