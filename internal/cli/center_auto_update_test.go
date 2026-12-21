package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Verifies: S2.7.6.
func TestSharedAutoUpdate(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "auto-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGER_HOME", root)
	path := filepath.Join(root, "manager")
	if cfg, err := readAutoUpdate(root); err != nil || cfg.Enabled {
		t.Fatal(cfg, err)
	}
	if err := setAutoUpdate(root, path, true); err != nil {
		t.Fatal(err)
	}
	a, _ := testApp(t)
	b, _ := testApp(t)
	now := time.Now()
	for _, app := range []*terminalApp{a, b} {
		d := app.partner.chat.direct
		d.build.path = path
		d.auto.quietSince = now
		if app.autoUpdate(now) || d.auto.state != "on" {
			t.Fatal("setting not shared")
		}
	}
	b.partner.chat.direct.build.path = path + "-other"
	if b.autoUpdate(now) || b.partner.chat.direct.auto.state != "off" {
		t.Fatal("different launcher followed config")
	}
	ch := a.partner.chat
	ch.draft.SetText("preserve", true)
	if a.autoUpdate(now.Add(time.Minute)) || ch.draft.GetText() != "preserve" || ch.direct.auto.state != "on" {
		t.Fatal("draft did not block restart")
	}
	if err := setAutoUpdate(root, path, false); err != nil {
		t.Fatal(err)
	}
	if a.autoUpdate(now) || ch.direct.auto.state != "off" {
		t.Fatal("did not disable live")
	}
	file := filepath.Join(root, "auto-update.json")
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".old", file); err != nil {
		t.Fatal(err)
	}
	if _, err := readAutoUpdate(root); err == nil {
		t.Fatal("followed symlink")
	}
	if err := setAutoUpdate(root, path, true); err == nil {
		t.Fatal("replaced symlink")
	}
}
