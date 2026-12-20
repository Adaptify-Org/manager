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

func TestPrivateWorkReference(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store := &TaskStore{dir: dir}
	ref := WorkRef{Team: "p-0123456789abcdef", Actor: "steward", Project: "work", Workspace: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Goal: "ABCDEFGHIJKL", Registration: 1}
	_, err := store.Update(0, func(b *TaskBoard) error {
		b.NextID = 1
		b.Cards = []TaskCard{{ID: 1, State: Idea, Text: "my note", Work: ref}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := (&TaskStore{dir: dir}).Load()
	if err != nil || loaded.Card(1).Work != ref {
		t.Fatal(loaded, err)
	}
	if _, err := store.Update(loaded.Revision, func(b *TaskBoard) error { b.Card(1).Work.Workspace = "../wrong"; return nil }); err == nil {
		t.Fatal("bad ref saved")
	}
	m := &PersonalManager{dir: dir, name: "private.json"}
	review, _ := (ManagerMemory{}).Review("question", "", "no chat")
	if _, err := m.ForWork(ref).Remember(review, ManagerReply{Text: "answer"}); err != nil {
		t.Fatal(err)
	}
	other := ref
	other.Actor = "edda"
	otherGoal := ref
	otherGoal.Goal = "BCDEFGHIJKLM"
	for _, otherStore := range []*PersonalManager{m, m.ForWork(other), m.ForWork(otherGoal)} {
		mem, err := otherStore.Load()
		if err != nil || len(mem.Exchanges) != 0 {
			t.Fatal("crossed history", mem, err)
		}
	}
	mem, err := m.ForWork(ref).Load()
	if err != nil || len(mem.Exchanges) != 1 {
		t.Fatal(mem, err)
	}
}
