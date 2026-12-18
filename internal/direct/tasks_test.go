package direct

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTaskStoreSnapshots(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", root} {
		s := &TaskStore{dir: dir}
		b, err := s.Update(0, func(b *TaskBoard) error {
			b.NextID++
			b.Cards = []TaskCard{{ID: 1, State: Focus, Text: "one"}}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		b.Card(1).Text = "mutated"
		if dir != "" {
			s = &TaskStore{dir: dir}
		}
		if _, err = s.Update(0, func(*TaskBoard) error { t.Fatal("stale edit invoked"); return nil }); err == nil {
			t.Fatal("stale save")
		}
		if _, err = s.Update(1, func(b *TaskBoard) error {
			b.NextID++
			b.Cards = append(b.Cards, TaskCard{ID: 2, State: Focus, Text: "two"})
			return nil
		}); err == nil {
			t.Fatal("two focused cards")
		}
		snapshot, err := s.Load()
		if err != nil || len(snapshot.Cards) != 1 || snapshot.Card(1).Text != "one" {
			t.Fatal(snapshot, err)
		}
	}
	path := filepath.Join(root, "tasks.json")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	s := &TaskStore{dir: root}
	if _, err := s.Load(); err == nil {
		t.Fatal("accepted unsafe file")
	}
}
