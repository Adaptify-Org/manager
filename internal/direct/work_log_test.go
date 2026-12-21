package direct

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/harness"
)

func privateEntry() WorkEntry {
	return WorkEntry{Work: WorkRef{Team: "p-0123456789abcdef", Registration: 1, Actor: "steward", Project: "work", Workspace: strings.Repeat("a", 64), Goal: "ABCDEFGHIJKL"}, Intent: 1, Scope: strings.Repeat("b", 64), Session: "0123456789abcdef", Directory: "/fixture", At: time.Now()}
}

func TestWorkLogDurableAndPrivate(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	e := privateEntry()
	s := &WorkStore{dir: root, scope: e.Scope}
	a := e
	a.Attempt = "started"
	l, err := s.Add(a)
	if err != nil {
		t.Fatal(err)
	}
	a.ID = l.NextID
	other := &WorkStore{dir: root, scope: e.Scope}
	e.Path = "dir/file.go"
	e.Code = ".M"
	if _, err = other.Add(e); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Remove(a, l.Revision); err == nil {
		t.Fatal("stale removal accepted")
	}
	a.Attempt = "interrupted"
	exit := 17
	a.Observe(1, WorkTool("go test ./not-stored"), time.Now(), Update{ShellExit: &exit, ToolDone: true})
	if l, err = s.Finish(a); err != nil || len(l.Entries) != 2 {
		t.Fatal(err, l)
	}
	if _, err = s.Finish(a); err == nil {
		t.Fatal("finished twice")
	}
	l.Entries[0].Results[0].Exit = 0
	l, err = other.Load()
	if err != nil || l.Entries[0].Results[0].Exit != 17 || l.Entries[0].Attempt != "interrupted" {
		t.Fatal(err, l)
	}
	if _, err = other.Add(e); err == nil {
		t.Fatal("duplicate file")
	}
	e.Intent++
	l, err = s.Add(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Remove(l.Entries[1], l.Revision); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "work-links.json")
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "not-stored") {
		t.Fatal(err, string(b))
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("not private", err)
	}
	if _, err := os.Stat(filepath.Join(root, "tasks.json")); !os.IsNotExist(err) {
		t.Fatal("changed old clients' task file")
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Load(); err == nil {
		t.Fatal("accepted unsafe links")
	}
	if _, err = s.Add(e); err == nil {
		t.Fatal("overwrote unsafe links")
	}
}

func TestWorkLogStaleFinishAndBounds(t *testing.T) {
	e := privateEntry()
	s := &WorkStore{scope: e.Scope}
	e.Attempt = "started"
	l, err := s.Add(e)
	if err != nil {
		t.Fatal(err)
	}
	e.ID = l.NextID
	if _, err := s.Remove(e, l.Revision); err != nil {
		t.Fatal(err)
	}
	e.Attempt = "returned"
	e.Turn = 2
	if _, err := s.Finish(e); err == nil {
		t.Fatal("resurrected deleted record")
	}
	bad := privateEntry()
	bad.Path = "../not-local"
	if _, err := s.Add(bad); err == nil {
		t.Fatal("accepted unsafe path")
	}
	bad = privateEntry()
	bad.Intent = 0
	if _, err := s.Add(bad); err == nil {
		t.Fatal("unversioned link")
	}
	bad = privateEntry()
	bad.Scope = strings.Repeat("c", 64)
	if _, err := s.Add(bad); err == nil {
		t.Fatal("cross-scope creation")
	}
	x := harness.Exchange{Prompt: "private", Results: []harness.Result{
		{Call: harness.Call{Name: "history", Input: "go test"}, Output: "exit=0"},
		{Call: harness.Call{Name: "shell", Input: "go test ./private"}, Output: "exit=7\nexit=0\nprivate"},
		{Call: harness.Call{Name: "shell", Input: "go test; echo ok"}, Output: "command timed out\nexit=0"},
		{Call: harness.Call{Name: "shell", Input: "echo x"}, Output: "nothing\nexit=0"},
	}}
	r := PreviousResults(x)
	if len(r.Results) != 3 || r.Results[0].Step != 2 || r.Results[0].Tool != "go test" || r.Results[0].Exit != 7 || !r.Results[0].At.IsZero() || r.Results[1].Status != "timeout" || r.Results[1].Tool != "shell" || r.Results[2].Status != "unknown" {
		t.Fatal(r)
	}
	for i := range 70 {
		r.Observe(i+5, "shell", time.Now(), Update{TimedOut: true})
	}
	if len(r.Results) != workResultsLimit || r.Omitted != 9 || r.Results[0].Step != 11 {
		t.Fatal(r)
	}
}

func TestWorkStoreRecentMetadata(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	session, err := openSession("local-shell", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.close()
	chat := &Chat{c: &conversation{session: session}}
	store := chat.WorkStore()
	if store == nil {
		t.Fatal("no personal home")
	}
	// Intentionally not decodable. Only stat may be needed for navigation.
	if err = os.WriteFile(filepath.Join(session.dir, "session.json"), []byte("not a transcript"), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := store.RecentChats()
	if err != nil || len(rows) != 1 || rows[0].ID != session.id || rows[0].Updated.IsZero() {
		t.Fatal(rows, err)
	}
	chat.c.launch.owner = "actor"
	if chat.WorkStore() != nil {
		t.Fatal("Actor inherited private links")
	}
	chat.c.launch.owner = ""
	t.Chdir(t.TempDir())
	if chat.WorkStore() != nil {
		t.Fatal("crossed launch scopes")
	}
}
