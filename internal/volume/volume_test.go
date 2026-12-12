package volume

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: F1.17.
func TestConfinedVolume(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(dir+"/docs", 0700))
	must(os.WriteFile(dir+"/docs/readme", []byte("allowed"), 0600))
	must(os.WriteFile(dir+"/private", []byte("hidden"), 0600))
	must(os.WriteFile(dir+"/big", make([]byte, 65537), 0600))
	must(os.WriteFile(dir+"/data", []byte{0}, 0600))
	must(os.Symlink("private", dir+"/link"))
	must(os.Symlink("docs", dir+"/alias"))
	must(os.Link(dir+"/private", dir+"/hard"))
	v := Storage{Root: dir, Files: []string{"docs/readme", "link", "alias/readme", "hard", "big", "data", "docs"}}
	if got, err := v.Read("docs/readme"); err != nil || got != "allowed" {
		t.Fatal(got, err)
	}
	for _, name := range []string{"private", "link", "alias/readme", "hard", "data", "docs", "big", "../private", "/private", "docs/../private", ".env", "docs//readme", ""} {
		if _, err := v.Read(name); err == nil {
			t.Fatal(name)
		}
	}
	for _, raw := range []string{"source:/work:rw", "/tmp:/work:ro", "src:/work/../here:ro", "src:work:ro", "src:/:ro", "src:/work", "src:/work:ro:ro"} {
		if _, _, ok := Parse(raw); ok {
			t.Fatal(raw)
		}
	}
	if ValidPath("/a/" + strings.Repeat("x", 700)) {
		t.Fatal("unbounded path")
	}
}
