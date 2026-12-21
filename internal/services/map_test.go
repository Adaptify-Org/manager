package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/board"
)

type mapProvider struct {
	boardTestMessenger
	review bool
	calls  int
	dir    string
	deny   bool
}

func (*mapProvider) PersistentShell() bool  { return true }
func (*mapProvider) UnlimitedShell() bool   { return false }
func (*mapProvider) DevelopmentShell() bool { return true }
func (p *mapProvider) ReviewShell() bool    { return p.review }
func (p *mapProvider) Board(in board.Input) (string, error) {
	p.calls++
	if p.deny {
		return "", errors.New("unavailable")
	}
	if in.Focus == nil || *in.Focus != "runtime/handoff" && *in.Focus != "." {
		return "", errors.New("not focused")
	}
	return `{"notes":[{"text":"peer lead"}]}`, nil
}
func (p *mapProvider) Shell(ctx context.Context, script string, _ time.Duration) (string, error) {
	p.calls++
	if p.dir == "" {
		return "exit=1\nprivate diagnostic", nil
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-s")
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	cmd.Dir = p.dir
	out, err := cmd.CombinedOutput()
	return "exit=0\n" + string(out), err
}

// Verifies: S1.21.7.
func TestScopeMapAccess(t *testing.T) {
	p := &mapProvider{}
	grants := []string{"board", "inbox", "shell"}
	query := `{"map":"runtime/handoff"}`
	for _, tt := range []struct {
		tools  []string
		review bool
		input  string
	}{
		{grants[:2], false, query}, {grants, true, query},
		{grants[:2], false, `{"find":"sketch"}`}, {grants, true, `{"find":"sketch"}`},
		{grants, false, `{"find":"  "}`}, {grants, false, `{"find":"first\nsecond"}`},
		{grants, false, `{"find":"hand", "map":"runtime/handoff"}`},
		{grants, false, `{"find":"hand", "finding":"x"}`},
		{grants, false, `{"map":"."}`}, {grants, false, `{"map":"../outside"}`},
		{grants, false, `{"map":"x'; exit 0"}`},
		{grants, false, `{"map":"runtime/handoff","watch":"."}`},
		{grants, false, `{"map":"runtime/handoff","finding":"x"}`},
		{grants, false, `{"map":"runtime/handoff","focus":"other"}`},
	} {
		p.review = tt.review
		if got, err := CallManager(t.Context(), p, tt.tools, "board", tt.input); err == nil || p.calls != 0 {
			t.Fatal(tt, got, err, p.calls)
		}
	}
	if _, err := CallManager(t.Context(), p, grants, "board", `{"focus":"runtime/handoff"}`); err != nil || p.calls != 1 {
		t.Fatal(err, p.calls)
	}
	for _, tt := range []struct {
		deny  bool
		calls int
	}{{true, 1}, {false, 2}} {
		p.deny = tt.deny
		p.calls = 0
		got, err := CallManager(t.Context(), p, grants, "board", query)
		if err == nil || got != "" || p.calls != tt.calls {
			t.Fatal(got, err, p.calls)
		}
	}
}

// Verifies: S1.21.7.
func TestScopeMap(t *testing.T) {
	p := &mapProvider{dir: t.TempDir()}
	cmd := exec.Command("git", "init", "--template=", p.dir)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		path := filepath.Join(p.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		got, err := CallManager(t.Context(), p, []string{"inbox", "board", "shell"}, "board", `{"map":"runtime/handoff"}`)
		if err != nil || !json.Valid([]byte(got)) || !strings.Contains(got, "peer lead") {
			t.Fatal(got, err)
		}
		return got
	}
	if got := read(); got != `{"now":{"notes":[{"text":"peer lead"}]}}` {
		t.Fatal(got)
	}
	write("runtime/handoff.go", "// Satisfies: S1.2.3.\nprivate code")
	write("runtime/handoff2.go", "// Satisfies: S1.2.30.")
	write("tests/quoted_test.go", `const example = "// Verifies: S1.2.3."`)
	write("tests/all_test.go", "// Verifies: S1.2.30.\n// Verifies: S1.2.3.")
	write("knowledge/spec/sections/R3/feature.md", "  - S1.2.3 Return the patch.\n  - S1.2.30 unrelated")
	write("knowledge/decision.md", "[source](../runtime/handoff.go)\nS1.2.3 keep isolated\nS1.2.30 unrelated\nruntime/handoff2 unrelated\nnotruntime/handoff unrelated\n")
	got := read()
	for _, want := range []string{"runtime/handoff.go", "tests/all_test.go:2", "feature.md:1 S1.2.3 Return the patch.", "decision.md:1", "keep isolated"} {
		if !strings.Contains(got, want) {
			t.Fatal(want, got)
		}
	}
	for _, bad := range []string{"handoff2", "unrelated", "private code", "all_test.go:1", "quoted_test.go"} {
		if strings.Contains(got, bad) {
			t.Fatal(bad, got)
		}
	}
	write("knowledge/decision.md", strings.Repeat("S1.2.3 "+strings.Repeat("x", 2048)+"\n", 8))
	if got := read(); strings.Contains(got, "keep isolated") || len(got) > 1200 || strings.Count(got, "decision.md:") != 3 || !strings.Contains(got, `"..."`) {
		t.Fatal(got)
	}
}

// Verifies: S1.21.7.
func TestKnowledgeSignals(t *testing.T) {
	p := &mapProvider{dir: t.TempDir()}
	if err := exec.Command("git", "init", "--template=", p.dir).Run(); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		path := filepath.Join(p.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(kind, value string) string {
		raw, _ := json.Marshal(map[string]string{kind: value})
		p.calls = 0
		got, err := CallManager(t.Context(), p, []string{"board", "inbox", "shell"}, "board", string(raw))
		if err != nil || !json.Valid([]byte(got)) || p.calls != 2 {
			t.Fatal(kind, value, err, got, p.calls)
		}
		return got
	}
	write("runtime/handoff.go", `package demo
// Satisfies: S1.2.3.
import (
	"time"
 alias "example.org/lib"
)
import "example.org/test"
var examples = []string{
 "not/imported",
}
`)
	write("knowledge/techniques/wrong.md", "Related: runtime/handoff2.go S1.2.30 example.org/lib/v2 not/imported\n")
	if got := read("map", "runtime/handoff"); strings.Contains(got, "related") {
		t.Fatal(got)
	}
	write(".agents/skills/check/SKILL.md", "Related: example.org/lib\nRelated: example.org/test\ncompare Staged RESULTS first\ncompare staged results again")
	write("knowledge/techniques/patch.md", "Related: S1.2.3\nprivate details S1.2.3\n")
	write("knowledge/techniques/third.md", "Related: runtime/handoff.go\n")
	got := read("map", "runtime/handoff")
	if !strings.Contains(got, `"related":[".agents/skills/check/SKILL.md","knowledge/techniques/patch.md"]`) || strings.Contains(got, "private details") || strings.Contains(got, "Staged") {
		t.Fatal(got)
	}
	write("knowledge/.gitignore", "ignored.md\n")
	write("knowledge/ignored.md", "staged results")
	write("README.md", "staged results")
	write("knowledge/other.md", "staged\nresults")
	if got := read("find", "results staged"); got != `{"matches":[".agents/skills/check/SKILL.md:3 compare Staged RESULTS first"]}` {
		t.Fatal(got)
	}
	for _, q := range []string{"no-such-term", ".*", "x'; touch unexpected; #", "$(touch unexpected)", "--help"} {
		if got := read("find", q); got != `{"matches":[]}` {
			t.Fatal(q, got)
		}
	}
	if _, err := os.Stat(filepath.Join(p.dir, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("query wasn't literal")
	}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		write("knowledge/"+name+".md", strings.Repeat("a", 512)+" can't "+strings.Repeat("b", 500))
	}
	if got := read("find", "can't"); strings.Count(got, "can't") != 5 || len(got) > 1280 {
		t.Fatal(got)
	}
	p.deny = true
	p.calls = 0
	if _, err := FindKnowledge(t.Context(), p, "private"); err == nil || p.calls != 1 {
		t.Fatal("ran without board permission")
	}
}
