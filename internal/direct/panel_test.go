package direct

import (
	"os"
	"path/filepath"
	"testing"

	"manager/internal/harness"
)

// Verifies: S2.7.6. Layout state must not change transcript contents,
// timestamps used by -c, or another chat's layout.
func TestPanelLayout(t *testing.T) {
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	open := func(id string) *Chat {
		t.Helper()
		s, err := openSession("", "", id, false)
		if err != nil {
			t.Fatal(err)
		}
		c := &conversation{session: s, Harness: &harness.Harness{}}
		if err := s.bind(c.Harness, "endpoint", "fixture-secret", "fixture"); err != nil {
			t.Fatal(err)
		}
		return &Chat{c: c, ID: s.id}
	}
	a := open("")
	b := open("")
	defer b.c.session.close()
	if !a.PanelLayout().Hidden {
		t.Fatal("new session unexpectedly docked")
	}
	for _, chat := range []*Chat{a, b} {
		if _, err := chat.SaveForRestart(); err != nil {
			t.Fatal(err)
		}
		if chat.PanelLayout() != (PanelLayout{}) {
			t.Fatal("old chat should default to Agent")
		}
	}
	path := filepath.Join(a.c.session.dir, "session.json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SavePanel(PanelLayout{Team: true, ChatPercent: 35}); err != nil {
		t.Fatal(err)
	}
	if err := b.SavePanel(PanelLayout{Hidden: true}); err != nil {
		t.Fatal(err)
	}
	a.c.session.close()
	a = open(a.ID)
	defer a.c.session.close()
	if a.PanelLayout() != (PanelLayout{Team: true, ChatPercent: 35}) || b.PanelLayout() != (PanelLayout{Hidden: true}) {
		t.Fatal("mixed session preferences")
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("rewrote saved conversation")
	}
	file := filepath.Join(a.c.session.dir, "panel.json")
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("panel file is not private")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != `{"chat_percent":35,"hidden":false,"team":true}` {
		t.Fatal("unexpected panel data", string(data))
	}
	if err := os.WriteFile(file, []byte(`{"team":true,"grant":"not allowed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !a.PanelLayout().Hidden || a.SavePanel(PanelLayout{}) == nil {
		t.Fatal("accepted unknown state")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(b.c.session.dir, "panel.json"), file); err != nil {
		t.Fatal(err)
	}
	if a.SavePanel(PanelLayout{}) == nil || !b.PanelLayout().Hidden {
		t.Fatal("followed symlink")
	}
}
