package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/shell"
)

// No count bounds the extra checkouts a terminal grant lists; each is
// still checked on its own.
// Verifies: S1.19.3.
func TestTerminalVolumes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("checkouts are refused to root")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	checkout := func(name string) string {
		dir := filepath.Join(base, name)
		if os.MkdirAll(filepath.Join(dir, ".git"), 0700) != nil ||
			os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/feature/test\n"), 0600) != nil {
			t.Fatal("cannot make a checkout")
		}
		return dir
	}
	profile := terminalProfile{Terminal: shell.Terminal{Root: checkout("main"), Branch: "feature/test", Workspace: strings.Repeat("a", 64)}}
	profile.Volumes = map[string]shell.Attachment{}
	for i := range 40 {
		profile.Volumes[fmt.Sprintf("extra%d", i)] = shell.Attachment{Root: checkout(fmt.Sprint(i)), Branch: "feature/test"}
	}
	if !profile.Valid() {
		t.Fatal("refused a grant with many checkouts")
	}
	profile.Volumes["self"] = shell.Attachment{Root: profile.Root, Branch: "feature/test"}
	if profile.Valid() {
		t.Fatal("accepted the grant's own checkout")
	}
}
