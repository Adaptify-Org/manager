package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/runtime"
)

// Verifies: S2.7.6.
func TestPartnerStatusScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MANAGER_HOME", home)
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha", "other"} {
		if err := Run([]string{"-p", name, "compose", "apply", "../../examples/native/compose.yaml"}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := selectProject("alpha")
	if err != nil {
		t.Fatal(err)
	}
	r, err := runtime.ReadStatus(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	r.Processes = append(r.Processes, runtime.Process{ID: strings.Repeat("A", 26), Actor: "claude", Status: "running", Permissions: []runtime.Permission{{ID: "private-id", Reason: "private text", State: "pending", Deadline: time.Now().Add(time.Hour)}}})
	save := func() string {
		t.Helper()
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Dir, "registry.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := save()
	lease, err := os.Create(filepath.Join(p.Dir, "claude.lease"))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	team, err := selectPartnerTeam("alpha")
	if err != nil {
		t.Fatal(err)
	}
	o, err := parse([]string{"center"})
	if err != nil {
		t.Fatal(err)
	}
	dashboard := &center{options: o}
	check := func(want string) {
		t.Helper()
		dashboard.refresh()
		if got := team.panelText(t.Context()); !strings.Contains(got, "claude · "+want) || !strings.Contains(got, "codex · blocked") || !strings.Contains(got, "2 Actors") {
			t.Fatal(got)
		}
		data, err := team.status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var actors []partnerActor
		if err := json.Unmarshal([]byte(data), &actors); err != nil || len(actors) != 2 || actors[0].State != want || actors[1].State != "blocked" {
			t.Fatal(data, err)
		}
		expected, _ := json.Marshal(actors)
		if string(expected) != data || strings.Contains(data, "private") || len(dashboard.rows) != 4 {
			t.Fatal("unexpected fields or scope", data)
		}
		for _, actor := range actors {
			matched := false
			for _, row := range dashboard.rows {
				if row.team.ID == p.ID && row.title == actor.Actor && row.tag == actor.State {
					matched = true
				}
			}
			if !matched {
				t.Fatal("dashboard disagreement", actor)
			}
		}
	}
	check("permission")
	if b, err := os.ReadFile(filepath.Join(p.Dir, "registry.json")); err != nil || string(b) != before {
		t.Fatal("status wrote registry")
	}
	r.Processes[0].Permissions = nil
	save()
	check("working")
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	check("blocked")
	r.Revision++
	save()
	if data, err := team.status(t.Context()); err == nil || data != "" {
		t.Fatal("stale binding", data)
	}
}
