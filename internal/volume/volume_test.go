package volume

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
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
	if got, err := v.Read("docs/readme", 0, 0); err != nil || got != "allowed" {
		t.Fatal(got, err)
	}
	for _, name := range []string{"private", "link", "alias/readme", "hard", "data", "docs", "../private", "/private", "docs/../private", ".env", "docs//readme", ""} {
		if _, err := v.Read(name, 0, 0); err == nil {
			t.Fatal(name)
		}
	}
	// A file past one part is not refused: each NUL-free part arrives in
	// turn, and a NUL in a part refuses that part.
	if _, err := v.Read("big", 0, 0); err == nil {
		t.Fatal("read NUL bytes")
	}
	if _, err := v.Read("docs/readme", 8, 0); err == nil {
		t.Fatal("read past the end")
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

// A file longer than one part answers in parts from an offset, each cut on
// whole characters, with a last line naming the next offset; the last part
// says it ends the file.
// Verifies: F1.17.
func TestReadParts(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("é", 50000) + "end"
	if err := os.WriteFile(dir+"/long", []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	v := Storage{Root: dir, Files: []string{"long"}}
	var got strings.Builder
	var offset int64
	for parts := 0; ; parts++ {
		answer, err := v.Read("long", offset, 0)
		if err != nil || parts > 3 {
			t.Fatal(err, parts)
		}
		body, note, _ := strings.Cut(answer, "\n[Manager showed bytes ")
		got.WriteString(body)
		if len(body) > ReadPart || !utf8.ValidString(body) {
			t.Fatal("part too long or cut inside a character")
		}
		if strings.HasSuffix(note, ", the end of the file.]") {
			break
		}
		_, next, ok := strings.Cut(note, "Read it again with offset ")
		if n, err := strconv.ParseInt(strings.TrimSuffix(next, " for the next part.]"), 10, 64); !ok || err != nil || n <= offset {
			t.Fatal(note)
		} else {
			offset = n
		}
	}
	if got.String() != text {
		t.Fatal("parts do not join to the file")
	}
	// An offset inside a character starts at the next whole one, and the
	// application's own part size applies.
	if answer, err := v.Read("long", 1, 100); err != nil || !strings.HasPrefix(answer, strings.Repeat("é", 50)+"\n[Manager showed bytes 2 to 102 of 100003. ") {
		t.Fatal(answer, err)
	}
	if tiny, err := v.Read("long", 0, 1); err != nil || !strings.HasPrefix(tiny, "é\n[Manager showed bytes 0 to 2 of 100003. Read it again with offset 2 ") {
		t.Fatal("a part smaller than a character did not move on", tiny, err)
	}
	if small, err := v.Read("long", int64(len(text)-3), 0); err != nil || small != "end\n[Manager showed bytes 100000 to 100003 of 100003, the end of the file.]" {
		t.Fatal(small, err)
	}
}
