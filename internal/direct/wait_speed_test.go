package direct

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/internal/harness"
)

// A fast mechanism check, not an inference benchmark. The worker and verifier
// are identical across strategies. The FIFO models a completion notification
// with existing Bash; there is no Manager job API or periodic observer here.
func TestWaitSpeed(t *testing.T) {
	if os.Getenv("MANAGER_WAIT_FIXTURE") != "1" {
		t.Skip("run make bench-wait")
	}
	type sample struct {
		elapsed  time.Duration
		requests int32
	}
	modes := []string{"foreground", "poll", "signal"}
	results := make(map[string][]sample)
	for i, duration := range []string{"0.12", "0.28", "0.44", "0.28", "0.44", "0.12"} {
		for n := range modes {
			mode := modes[(i+n)%len(modes)]
			t.Run(mode+"-"+duration, func(t *testing.T) {
				cwd := t.TempDir()
				if mode == "signal" {
					// A cancelled reader must not leave the worker blocked
					// opening the FIFO for its final status write.
					t.Cleanup(func() {
						f, err := os.OpenFile(filepath.Join(cwd, "ready"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
						if err == nil {
							f.Close()
						}
					})
				}
				worker := "set -e\necho start >> starts\nsleep " + duration + "\nprintf verified > temp && mv temp result\n"
				if err := os.WriteFile(filepath.Join(cwd, "job"), []byte(worker), 0600); err != nil {
					t.Fatal(err)
				}
				start := map[string]string{
					"foreground": "bash job && cat result",
					"poll":       "bash job </dev/null >log 2>&1 & echo started",
					"signal":     "mkfifo ready || exit 1; (bash job; echo $? > ready) </dev/null >log 2>&1 & echo started",
				}[mode]
				c, calls := testEngine(t, func(n int, body string) string {
					if n == 1 {
						return batch(start)
					}
					var req struct {
						Messages []struct{ Role, Content string }
					}
					if err := json.Unmarshal([]byte(body), &req); err != nil {
						t.Error(err)
						return doneReply
					}
					last := ""
					for _, m := range req.Messages {
						if m.Role == "tool" {
							last = m.Content
						}
					}
					if last == "exit=0\nverified" {
						return doneReply
					}
					if !strings.HasPrefix(last, "exit=0\n") || n > 12 {
						t.Errorf("unexpected observation: %q", last)
						return doneReply
					}
					if mode == "poll" {
						return batch("sleep 0.10; if test -f result; then cat result; else echo pending; fi")
					}
					if mode == "signal" && n == 2 {
						return batch(`read -r code < ready && test "$code" = 0 && cat result`)
					}
					t.Errorf("missing completion: %q", last)
					return doneReply
				})
				c.live = true
				c.cwd = cwd
				c.Tools = harness.Tools{"shell": func(ctx context.Context, s string) (string, error) {
					return localCommand(ctx, cwd, filepath.Join(c.Boundaries.TranscriptDir, "transcript.json"), s)
				}}
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				defer cancel()
				now := time.Now()
				answer, err := (&Chat{c: c}).Submit(ctx, "Run the job once and verify the result.", func(Update) {})
				elapsed := time.Since(now)
				if err != nil || answer != "finished" {
					t.Fatal(answer, err)
				}
				for file, want := range map[string]string{"starts": "start\n", "result": "verified"} {
					if b, e := os.ReadFile(filepath.Join(cwd, file)); e != nil || string(b) != want {
						t.Fatalf("%s: %q %v", file, b, e)
					}
				}
				if mode == "foreground" && calls.Load() != 2 || mode == "signal" && calls.Load() != 3 {
					t.Fatalf("unexpected calls: %d", calls.Load())
				}
				results[mode] = append(results[mode], sample{elapsed, calls.Load()})
			})
		}
	}
	if t.Failed() {
		return
	}
	for _, mode := range modes {
		var times []time.Duration
		var calls int32
		for _, s := range results[mode] {
			times = append(times, s.elapsed)
			calls += s.requests
		}
		if len(times) == 0 {
			continue
		}
		slices.Sort(times)
		mid := len(times) / 2
		t.Logf("%s: %d verified, median %s, %d mock model calls", mode, len(times), ((times[mid-1] + times[mid]) / 2).Round(time.Millisecond), calls)
	}
}
