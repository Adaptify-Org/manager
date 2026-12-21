package agent

import (
	"math"
	"strings"
	"testing"
	"time"

	"manager/internal/services"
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

// Any positive duration and any timeout_seconds can be set. Only a value a
// Go duration cannot hold is refused.
// Verifies: F1.14.
func TestLongDurations(t *testing.T) {
	for _, d := range []string{"11m", "8h", "720h"} {
		if err := (&Limits{Duration: d}).validate(); err != nil {
			t.Error(d, err)
		}
	}
	a := Agentfile{Version: 1, Driver: "docker-agent", Model: "openai/gpt-5", Timeout: 86400}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	team := Team{Actors: map[string]Actor{"worker": {Agent: a}}}
	if team.Timeout("worker") != 24*time.Hour {
		t.Fatal(team.Timeout("worker"))
	}
	a.Timeout = int(math.MaxInt64/int64(time.Second)) + 1
	if err := a.validate(); err == nil || !strings.Contains(err.Error(), "timeout_seconds") {
		t.Fatal("accepted a timeout past a Go duration")
	}
}

// The application sets how much of a command's output an answer shows, up
// to the bound of one request, for a model driver only.
// Verifies: F1.21.
func TestOutputBytes(t *testing.T) {
	a := Agentfile{Version: 1, Driver: "docker-agent", Model: "openai/gpt-5"}
	for n, ok := range map[int]bool{0: true, 1: true, 64 << 10: true, services.RequestLimit: true, -1: false, services.RequestLimit + 1: false} {
		a.Output = n
		if err := a.validate(); (err == nil) != ok {
			t.Error(n, err)
		}
	}
	echo := Agentfile{Version: 1, Driver: "echo", Output: 4096}
	if echo.validate() == nil {
		t.Error("output_bytes accepted for a driver without a shell")
	}
}
