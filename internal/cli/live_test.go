package cli

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"manager/internal/driver"
	stats "manager/internal/usage"
)

// A task that has not reported a model call shows no model call count.
// Verifies: F2.17.
func TestLivePending(t *testing.T) {
	now, elapsed := time.Now(), int64(1000)
	r := stats.Report{SampledAt: &now, Totals: stats.Summary{Running: 1}, Actors: []stats.Actor{{Actor: "chat"}},
		Runs: []stats.Run{{Actor: "chat", Driver: "docker-agent", Connection: "approved", TokenStatus: "pending",
			ElapsedMS: &elapsed, RequestID: "req", Usage: &driver.Usage{}}}}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	err = options{}.printLive(r)
	os.Stdout = stdout
	write.Close()
	out, _ := io.ReadAll(read)
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(line, "req") {
			if f := strings.Fields(line); err != nil || len(f) != 11 || f[5] != "pending" || f[6] != "-" {
				t.Fatalf("%q %v", line, err)
			}
			return
		}
	}
	t.Fatalf("no running row: %s", out)
}
