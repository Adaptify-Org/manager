package runtime

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A project's engine and gate files stay within outputFiles together: a
// new one removes the oldest until the rest fit, never itself and no
// other file.
// Verifies: F1.7, S1.21.2.
func TestEngineFilesBounded(t *testing.T) {
	h := &Host{home: t.TempDir()}
	words := bytes.Repeat([]byte("w"), 32<<10)
	var ids []string
	for i := range outputFiles / len(words) {
		id := rand.Text()
		path := EnginePath(h.home, id)
		if i%2 == 1 {
			path = GatePath(h.home, id)
		}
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
		path := EnginePath(h.home, id)
		if i%2 == 1 && i < len(ids) {
			path = GatePath(h.home, id)
		}
		if _, err := os.Stat(path); (err == nil) != (i > 0) {
			t.Fatal(i, err)
		}
	}
	// A gate file over the bound leaves only itself.
	gate := rand.Text()
	if os.WriteFile(GatePath(h.home, gate), bytes.Repeat([]byte("g"), outputFiles+1), 0600) != nil {
		t.Fatal(gate)
	}
	h.pruneOutputFiles(GatePath(h.home, gate))
	for _, id := range append(ids, newest) {
		if _, err := os.Stat(EnginePath(h.home, id)); err == nil {
			t.Fatal("an engine file stayed", id)
		}
		if _, err := os.Stat(GatePath(h.home, id)); err == nil {
			t.Fatal("a gate file stayed", id)
		}
	}
	if _, err := os.Stat(GatePath(h.home, gate)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}
