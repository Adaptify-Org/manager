package direct

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrientationSearchFallback(t *testing.T) {
	cwd, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	for _, name := range []string{"grep", "rg"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
		snapshot := orientation(cwd)
		if !strings.Contains(snapshot, `"on_PATH":["`+name+`"]`) {
			t.Fatalf("expected only %s to be advertised: %s", name, snapshot)
		}
		if name == "rg" && strings.Contains(snapshot, `"grep"`) {
			t.Fatalf("grep should be omitted, not marked missing: %s", snapshot)
		}
	}
}
