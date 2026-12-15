package runtime

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A project's engine files stay within engineFiles: a new one removes the
// oldest until the rest fit, never itself and no other file.
// Verifies: F1.7.
func TestEngineFilesBounded(t *testing.T) {
	h := &Host{home: t.TempDir()}
	words := bytes.Repeat([]byte("w"), 32<<10)
	var ids []string
	for i := range engineFiles / len(words) {
		id := rand.Text()
		path := EnginePath(h.home, id)
		at := time.Now().Add(time.Duration(i-100) * time.Minute)
		if os.WriteFile(path, words, 0600) != nil || os.Chtimes(path, at, at) != nil {
			t.Fatal(path)
		}
		ids = append(ids, id)
	}
	other := filepath.Join(h.home, "registry.json")
	if os.WriteFile(other, words, 0600) != nil {
		t.Fatal(other)
	}
	newest := rand.Text()
	h.keepEngineWords(newest, words)
	for i, id := range append(ids, newest) {
		if _, err := os.Stat(EnginePath(h.home, id)); (err == nil) != (i > 0) {
			t.Fatal(i, err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}
