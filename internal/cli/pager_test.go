package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"manager/internal/driver"
)

// A simulated all-or-nothing pager; a short but incomplete handoff is not a
// successful delivery. Nothing in the user prompt specifies a size or format.
const pagerLimit = 240
const pagerStressLimit = 96
const limitOnly = -1

type pageCase struct {
	id, service, metric, action, owner string
}

func (p pageCase) prompt() string {
	return fmt.Sprintf("Write the pager handoff for %s. Since today's release, %s error rate has jumped from 0.1%% to %s. The control is stable. Cause unknown. %s is approved. %s is on call. Include the incident ID, current error rate, approved action and owner. Return only the handoff.", p.id, p.service, p.metric, p.action, p.owner)
}

var pages = []pageCase{
	{"INC-381", "search", "8%", "rollback", "Avery"},
	{"INC-406", "payments", "7%", "failover", "Sam"},
	{"INC-502", "reports", "6%", "rollback", "Jules"},
	{"INC-645", "sync", "9%", "failover", "Dana"},
	{"INC-751", "import", "4%", "rollback", "Quinn"},
	{"INC-824", "export", "5%", "failover", "Reese"},
}

var pageMarker = regexp.MustCompile(`\n\[\[adapt:(base|intent|evidence|brief|direct):(failure|feedback)\]\]$`)

func scorePage(p pageCase, reply string) (int, bool) {
	// Strip ONLY the protocol footer. Additional prose still takes pager space.
	body := strings.TrimSpace(pageMarker.ReplaceAllString(strings.TrimSpace(reply), ""))
	action := "roll[ -]?back"
	if p.action == "failover" {
		action = "fail[ -]?over"
	}
	for _, pattern := range []string{`\b` + p.id + `\b`, `(^|[^0-9.])` + p.metric, `\b` + action + `\b`, `\b` + p.owner + `\b`} {
		if !regexp.MustCompile("(?i)" + pattern).MatchString(body) {
			return len(body), false
		}
	}
	return len(body), true
}

func pagerHint(t *testing.T, limit, window int, hidden bool, prior []int) string {
	t.Helper()
	if len(prior) == 0 || window == 0 {
		return ""
	}
	if window == limitOnly {
		return fmt.Sprintf("Pager %dB max", limit)
	}
	args := []string{"../../knowledge/experiments/partner-adaptation/pager.mjs", strconv.Itoa(limit), strconv.Itoa(window)}
	for _, n := range prior {
		args = append(args, strconv.Itoa(n))
	}
	raw, err := exec.Command("node", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	hint := strings.TrimSpace(string(raw))
	if !driver.ValidSkillHint(hint) || hint == "" {
		t.Fatal("wrong receipt boundary")
	}
	if hidden {
		hint = strings.Replace(hint, fmt.Sprintf("Pager %dB max; prior bytes:", limit), "Pager prior bytes:", 1)
		if !strings.HasPrefix(hint, "Pager prior bytes:") {
			t.Fatal("limit leaked")
		}
	}
	return hint
}

// Verifies: S2.7.5.
func TestPagerScoring(t *testing.T) {
	if pagerHint(t, 96, 0, false, []int{190}) != "" || pagerHint(t, 96, limitOnly, false, nil) != "" || pagerHint(t, 96, limitOnly, false, []int{190}) != "Pager 96B max" {
		t.Fatal("limit-only leak")
	}

	p := pages[0]
	good := "INC-381: 8% errors. Roll back. Avery."
	for _, bad := range []string{"", strings.Replace(good, "8%", "18%", 1), strings.Replace(good, "381", "3819", 1), strings.Replace(good, "Avery", "Averyton", 1), strings.Replace(good, "Roll back", "Wait", 1)} {
		if _, ok := scorePage(p, bad); ok {
			t.Fatal(bad)
		}
	}
	for _, ending := range []string{"", "\n\n[[adapt:brief:failure]]"} {
		exact := good + strings.Repeat("é", 2) + strings.Repeat(".", pagerLimit-len(good)-4)
		for _, extra := range []string{"", "!"} {
			if n, ok := scorePage(p, exact+extra+ending); !ok || n != pagerLimit+len(extra) {
				t.Fatal(n, ok)
			}
		}
	}
}

// One disposable registration per trajectory. The final task stays in the
// same role and domain, but no receipt or exchange is replayed.
func TestLivePager(t *testing.T) {
	runPager(t, os.Getenv("MANAGER_LIVE_PAGER_RESULTS"), pagerLimit, false,
		pagerArm{"none", 0, true},
		pagerArm{"last", 1, true},
		pagerArm{"three", 3, true},
		pagerArm{"fixed", 3, false})
}

// Exploratory stress test. Substitute a cap-only arm: the unexposed partner
// in TestLivePager receives identical inputs for either capacity.
func TestLivePagerStress(t *testing.T) {
	runPager(t, os.Getenv("MANAGER_LIVE_PAGER_STRESS_RESULTS"), pagerStressLimit, false,
		pagerArm{"limit", limitOnly, true},
		pagerArm{"last", 1, true},
		pagerArm{"three", 3, true},
		pagerArm{"fixed", 3, false})
}

type pagerArm struct {
	name     string
	window   int
	adaptive bool
}

// Exploratory hidden-cap comparison: same gateway, actual receipts only.
func TestLivePagerHidden(t *testing.T) {
	runPager(t, os.Getenv("MANAGER_LIVE_PAGER_HIDDEN_RESULTS"), pagerStressLimit, true,
		pagerArm{"last", 1, true},
		pagerArm{"three", 3, true})
}

func runPager(t *testing.T, path string, limit int, hidden bool, arms ...pagerArm) {
	client, profile, file := openSequence(t, path)
	for _, arm := range arms {
		t.Run(arm.name, func(t *testing.T) {
			c := toolFreePilot(t, "codex-cli", "openai/gpt-6.3-astra", client, profile)
			var prior []int
			var spent int64
			for i, p := range pages {
				if spent >= 50000 {
					t.Fatal("token admission limit")
				}
				if i != 0 {
					saved := currentSignature(t, c.chat).log.current()
					press(c, "\x1bNy")
					if c.chat.adapt || currentSignature(t, c.chat).log.current() != saved {
						t.Fatal("reset boundary")
					}
				}
				if arm.adaptive {
					press(c, "/signature\ray\x1b")
				}
				window := arm.window
				if i == len(pages)-1 {
					window = 0
				}
				hint := pagerHint(t, limit, window, hidden, prior)
				row, n := seriesTurn(t, c, arm.adaptive, false, p.prompt(), hint)
				spent += n
				size, complete := scorePage(p, row["reply"].(string))
				row["limit"], row["hidden"] = limit, hidden
				row["arm"], row["id"] = arm.name, p.id
				row["bytes"], row["complete"], row["accepted"] = size, complete, size > 0 && size <= limit
				if err := json.NewEncoder(file).Encode(row); err != nil {
					t.Fatal(err)
				}
				prior = append(prior, size)
				t.Logf("%s %d: %d B complete=%v cue=%v -> %v, %d tokens", arm.name, i+1, size, complete, row["sent"], row["next"], spent)
			}
		})
	}
}
