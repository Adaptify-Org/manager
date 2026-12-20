package direct

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPreviewSessionRecovery(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	s := new(previewLogs)
	defer s.close()
	cwd := t.TempDir()
	command := `test ! -e started || exit 99; echo once >> started; for i in {1..3000}; do printf 'step %05d is still running\n' "$i"; if [ "$i" = 800 ]; then echo 'receipt: violet-200'; fi; done; echo 'worker closed' >&2; exit 7`
	got, err := runWithLogs(t.Context(), cwd, "", command, 10, s)
	if err != nil || !strings.HasPrefix(got, "exit=7\n") || strings.Contains(got, "violet-200") || !strings.Contains(got, "worker closed") {
		t.Fatal("wrong first observation", err)
	}
	m := regexp.MustCompile(`\[session output: [0-9]+ bytes, "([^"]+)"\]$`).FindStringSubmatch(got)
	if len(m) != 2 {
		t.Fatal("no file reference")
	}
	path := m[1]
	for p, want := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		st, e := os.Stat(p)
		if e != nil || st.Mode().Perm() != want {
			t.Fatal("permissions", e)
		}
	}
	got, err = runWithLogs(t.Context(), cwd, "", `grep '^receipt:' "`+path+`"; cat started`, 10, s)
	if err != nil || got != "exit=0\nreceipt: violet-200\nonce\n" {
		t.Fatal(got, err)
	}
	s.close()
	if _, err = os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file left after close")
	}
}

func TestPreviewSessionBounds(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	s := new(previewLogs)
	defer s.close()
	for _, raw := range [][]byte{[]byte("short"), bytes.Repeat([]byte{0}, 20000), bytes.Repeat([]byte("x"), previewCap+1)} {
		var w compactOutput
		w.Write(raw)
		if strings.Contains(s.preview(&w), "[session output:") || s.root != nil {
			t.Fatal("unexpected file")
		}
	}
	var w compactOutput
	w.Write(bytes.Repeat([]byte("same line repeated\n"), 3000))
	for range 8 {
		if !strings.Contains(s.preview(&w), "[session output:") {
			t.Fatal("missing file")
		}
	}
	if !strings.Contains(s.preview(&w), "session limit") {
		t.Fatal("no limit")
	}
	files, err := os.ReadDir(s.dir)
	if err != nil || len(files) != 8 {
		t.Fatal("unexpected file count")
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(s.dir, f.Name()))
		if err != nil || !bytes.Equal(got, w.raw) {
			t.Fatal("raw output not preserved")
		}
	}
	t.Setenv("TMPDIR", filepath.Join(s.dir, "missing"))
	unavailable := new(previewLogs)
	defer unavailable.close()
	if !strings.Contains(unavailable.preview(&w), "storage error") {
		t.Fatal("missing storage warning")
	}
}

func TestPreviewKeepsSmallOverruns(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	s := new(previewLogs)
	defer s.close()
	const cutoff = 2*previewEdge + previewMiddle
	for _, raw := range []string{
		strings.Repeat("a", cutoff+1),
		strings.Repeat("界", cutoff/3) + "0123456789abcdefg",
	} {
		var w compactOutput
		w.Write([]byte(raw))
		for range 8 {
			if got := s.preview(&w); got != raw || s.root != nil || s.count != 0 {
				t.Fatal("short omission expanded the result or used a log slot")
			}
		}
	}
	var long compactOutput
	long.Write(bytes.Repeat([]byte("b"), 2*cutoff))
	if got := s.preview(&long); !strings.Contains(got, "[session output:") || s.count != 1 || len(got) >= len(long.raw) {
		t.Fatal("long output lost recovery")
	}
}
