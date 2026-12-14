package agent

import (
	"testing"
	"time"
)

// Verifies: F1.14.
func TestUnlimitedPolicy(t *testing.T) {
	for _, test := range []struct {
		team, actor string
		seconds     int
		want        time.Duration
	}{
		{"", "", 0, 2 * time.Minute},
		{"unlimited", "", 0, 0},
		{"", "unlimited", 0, 0},
		{"5m", "unlimited", 0, 5 * time.Minute},
		{"unlimited", "1m", 0, time.Minute},
		{"unlimited", "unlimited", 45, 45 * time.Second},
	} {
		a := Actor{Agent: Agentfile{Timeout: test.seconds}, Limits: &Limits{Duration: test.actor}}
		team := Team{Limits: &Limits{Duration: test.team}, Actors: map[string]Actor{"worker": a}}
		if team.Limits.validate() != nil || a.Limits.validate() != nil || team.Timeout("worker") != test.want {
			t.Fatalf("unexpected duration for %+v", test)
		}
	}
}
