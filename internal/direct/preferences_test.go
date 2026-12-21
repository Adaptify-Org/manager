package direct

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: S2.7.6.
func TestRememberedLaunch(t *testing.T) {
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	for _, k := range []string{"MANAGER_MODEL", "MANAGER_BASE_URL", "MANAGER_API_KEY"} {
		t.Setenv(k, "")
	}
	const local = "http://127.0.0.1:8317/v1"
	t.Setenv("KB_OPENAI_BASE_URL", local)
	t.Setenv("KB_API_KEY_OPENAI", "fixture-secret")
	load := func(reset bool) preferences {
		t.Helper()
		p, err := loadPreferences(reset)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	cwd := t.TempDir()
	t.Chdir(cwd)
	p := load(false)
	var out strings.Builder
	b, k, m, cancel := p.connection(strings.NewReader("\n"), &out, true, "")
	if cancel || m != "gpt-6-luna" || !strings.Contains(out.String(), m) {
		t.Fatal("Enter should select the displayed model")
	}
	if !p.chooseShell(strings.NewReader("y\n"), &out, cwd, b, k, m) {
		t.Fatal("not granted")
	}
	if err := p.save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(p.dir, "choices.json"))
	if err != nil || strings.Contains(string(data), k) {
		t.Fatal("key in settings", err)
	}
	p = load(false)
	out.Reset()
	if _, _, id, c := p.connection(strings.NewReader(""), &out, true, ""); c || id != m || !p.chooseShell(strings.NewReader(""), &out, cwd, b, k, m) || out.Len() != 0 {
		t.Fatal("prompt on second launch", out.String())
	}
	if p.chooseShell(strings.NewReader(""), io.Discard, cwd, b, k, "other") || p.chooseShell(strings.NewReader(""), io.Discard, cwd, b, "another", m) {
		t.Fatal("trust crossed model/account")
	}
	if _, key, _, _ := p.connection(strings.NewReader(""), io.Discard, false, ""); key != "" {
		t.Fatal("promptless noninteractive fallback")
	}
	t.Setenv("KB_API_KEY_OPENAI", "another")
	if _, _, _, c := p.connection(strings.NewReader(""), io.Discard, true, ""); !c {
		t.Fatal("gateway account change not confirmed")
	}
	p = load(true)
	if p.Trust != "" || p.Model != "" {
		t.Fatal("reset failed")
	}
	t.Chdir(t.TempDir())
	p = load(false)
	if p.Trust != "" || p.Model != "" {
		t.Fatal("preferences escaped folder")
	}
	if !p.chooseShell(strings.NewReader("once\n"), io.Discard, cwd, b, k, m) || p.Trust != "" {
		t.Fatal("one-time grant persisted")
	}
}
