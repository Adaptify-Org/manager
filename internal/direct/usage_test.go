package direct

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/harness"
)

func TestAccountUsageSavedTurns(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("KB_OPENAI_BASE_URL", "")
	t.Setenv("FREEHAND_AUTH_BASE", "")
	_, calls := testEngine(t, func(_ int, _ string) string { return doneReply })
	for _, args := range [][]string{{"-p", "private prompt"}, {"-c", "--fork", "-p", "branch"}, {"-c", "-p", "continue"}, {"--ephemeral", "-p", "temporary"}} {
		if err := Run(args); err != nil {
			t.Fatal(err)
		}
	}
	base := os.Getenv("MANAGER_BASE_URL")
	id := accountLabel(base, "fixture-key")
	got := accountUsage(id)
	for _, want := range []string{id + " · current", "Input   1128", "Output  90", "Cached  360"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "private") || strings.Contains(got, "fixture") || strings.Contains(got, base) || calls.Load() != 4 {
		t.Fatal(got, calls.Load())
	}
	// Turning to a different project or model must not split an account.
	t.Chdir(t.TempDir())
	if err := Run([]string{"--model", "other", "-p", "new"}); err != nil {
		t.Fatal(err)
	}
	if got := accountUsage(id); strings.Count(got, id) != 1 || !strings.Contains(got, "Input   1504") {
		t.Fatal(got)
	}
}

func TestAccountUsagePrivateRegistrations(t *testing.T) {
	_, login := runnerFixture(t)
	one := login("private-user-one")
	dir, _ := harnessDir("chatgpt")
	path := filepath.Join(dir, "auth.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var auth struct {
		Active   string                     `json:"active"`
		Accounts map[string]json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(data, &auth); err != nil {
		t.Fatal(err)
	}
	auth.Accounts["private-user-two"] = json.RawMessage(strings.ReplaceAll(string(auth.Accounts[auth.Active]), "private-user-one", "private-user-two"))
	both, _ := json.Marshal(auth)
	if err := os.WriteFile(path, both, 0600); err != nil {
		t.Fatal(err)
	}
	id := accountLabel("chatgpt:"+chatGPTBase, one)
	s, err := openSession("chatgpt:", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	h := &harness.Harness{}
	if err := s.bind(h, "chatgpt:"+chatGPTBase, one, "fixture"); err != nil {
		t.Fatal(err)
	}
	s.usage.record(time.Now(), lastCounts(harness.Tokens{Input: 42, Output: 9}))
	s.usage.record(time.Now(), lastCounts(harness.Tokens{Input: 13}))
	if err := s.save(h); err != nil {
		t.Fatal(err)
	}
	got := accountUsage(id)
	if !strings.HasPrefix(got, id+" · current") || strings.Count(got, "ChatGPT ") != 2 || !strings.Contains(got, "Gateway ") || !strings.Contains(got, "Input   55") || !strings.Contains(got, "Output  9 (partial)") || !strings.Contains(got, "Cached  unknown") || strings.Contains(got, "private") || strings.Contains(got, "secret") {
		t.Fatal(got)
	}
	if current, err := chatGPTIdentity(); err != nil || current != one {
		t.Fatal("account changed", err)
	}
	data, err = os.ReadFile(filepath.Join(s.dir, "usage.json"))
	if err != nil || strings.Contains(string(data), one) || strings.Contains(string(data), "private") {
		t.Fatal("private data in usage sidecar", err)
	}
	if err := os.Chmod(filepath.Join(s.dir, "usage.json"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := accountUsage(id); strings.Contains(got, "Input   55") || !strings.Contains(got, "not indexed") {
		t.Fatal(got)
	}
}

func TestRollingWeekUsesTurnTime(t *testing.T) {
	now := time.Date(2030, 7, 5, 12, 30, 0, 0, time.UTC)
	cutoff := now.Add(-168 * time.Hour)
	u := sessionUsage{usageCounts: lastCounts(harness.Tokens{Input: 900})}
	for i, at := range []time.Time{cutoff, cutoff.Add(time.Second), now, now.Add(time.Hour)} {
		u.Recent = append(u.Recent, usageSample{At: at.Unix(), usageCounts: lastCounts(harness.Tokens{Input: 1 << i})})
	}
	var sum sessionUsage
	sum.addRecent(&u, now)
	if sum.Calls != 2 || sum.Input != 6 || !sum.Partial {
		t.Fatalf("unexpected week: %+v", sum)
	}
	sum = sessionUsage{}
	sum.addRecent(&u, now.Add(time.Second))
	if sum.Calls != 1 || sum.Input != 4 {
		t.Fatalf("window did not advance: %+v", sum)
	}
}
