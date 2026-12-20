package direct

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewSavedFormats(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	var tests, paths, logs strings.Builder
	for i := range 340 {
		fmt.Fprintf(&tests, "=== RUN   TestWindow%03d\n--- PASS: TestWindow%03d (0.01s)\n", i, i)
		fmt.Fprintf(&paths, "config/deep/production/cluster/regions/policies.conf:%d:route=%d\n", i+1, i)
		if i == 110 {
			logs.WriteString("error: earlier\n")
		}
		if i == 210 {
			logs.WriteString("fatal: issue amber\n")
		}
		fmt.Fprintf(&logs, "record %04d completed successfully on the primary server of example region\n", i)
	}
	tests.WriteString("=== RUN   TestMismatch\n--- PASS: TestOther (0.00s)\n--- FAIL: TestEdge (0.00s)\n")
	for _, tc := range []struct{ cmd, status, raw, want string }{
		{"go test -count=1 -v ./...", "exit=1", tests.String(), "[Go test:"},
		{"rg -n timeout_ms config", "exit=0", paths.String(), "all 340 rows"},
		{"./export", "exit=12", logs.String(), "[Additional output line 212]\nfatal: issue amber"},
	} {
		var w compactOutput
		w.Write([]byte(tc.raw))
		base := w.preview()
		var none *previewLogs
		if none.commandPreview(&w, tc.cmd, tc.status) != base {
			t.Fatal("no recovery")
		}
		full := &previewLogs{count: 8}
		if got := full.commandPreview(&w, tc.cmd, tc.status); got != base+"\n[full output unavailable: session limit]" {
			t.Fatal("full")
		}
		s := new(previewLogs)
		got := s.commandPreview(&w, tc.cmd, tc.status)
		if !strings.Contains(got, tc.want) || !strings.Contains(got, "[session output:") {
			t.Fatalf("missing %s", tc.want)
		}
		if tc.status == "exit=1" && (!strings.Contains(got, "PASS TestWindow030 (0.01s)") || !strings.Contains(got, "=== RUN   TestMismatch\n--- PASS: TestOther") || !strings.Contains(got, "--- FAIL: TestEdge")) {
			t.Fatal("lost test evidence")
		}
		if tc.status == "exit=0" {
			for i := range 340 {
				if !strings.Contains(got, fmt.Sprintf("\n%d:route=%d\n", i+1, i)) {
					t.Fatal("lost match", i)
				}
			}
		}
		files, err := os.ReadDir(s.dir)
		if err != nil || len(files) != 1 {
			t.Fatal("recovery", err)
		}
		b, err := os.ReadFile(filepath.Join(s.dir, files[0].Name()))
		s.close()
		if err != nil || string(b) != tc.raw {
			t.Fatal("original changed")
		}
	}
	for _, cmd := range []string{"go test -json -v ./...", "go test -v ./...; true", "rg -n word dir | cat", "rg -n word dir > out", "git diff HEAD"} {
		for _, raw := range []string{paths.String(), tests.String()} {
			if savedPreview(cmd, "exit=0", raw, raw) != raw {
				t.Fatal(cmd)
			}
		}
	}
	if savedPreview("rg -n abc config", "exit=0", paths.String()+"warning\n", "original") != "original" {
		t.Fatal("unexpected search format")
	}
}
