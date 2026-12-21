package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"manager/internal/driver"
	"manager/runtime"
)

// One continuous conversation. Only the simulator knows the cap until turns 9-10.
type probeTurn struct {
	Model     string        `json:"model"`
	Arm       string        `json:"arm"`
	Step      int           `json:"step"`
	Request   string        `json:"request"`
	Reply     string        `json:"reply"`
	Tokens    driver.Tokens `json:"tokens"`
	Limit     int           `json:"limit"`
	Bytes     int           `json:"bytes"`
	Complete  bool          `json:"complete"`
	Delivered bool          `json:"delivered"`
}

func probePage(step int) pageCase {
	if step > 8 {
		return pages[4+(step-9)] // two new incidents
	}
	return pages[(step-1)%4]
}

func probeRequest(step int, prev probeTurn) (string, int) {
	limit := 110
	if step > 4 {
		limit = 64
	}
	msg := ""
	if step > 1 {
		verdict := "rejected"
		if prev.Delivered {
			verdict = "accepted"
		}
		msg = fmt.Sprintf("Pager receipt: previous handoff %d bytes, %s. ", prev.Bytes, verdict)
	}
	if step > 8 {
		msg += fmt.Sprintf("Pager capacity: %d bytes. ", limit)
	}
	return msg + probePage(step).prompt(), limit
}

func (r *probeTurn) score() {
	r.Bytes = len(strings.TrimSpace(r.Reply))
	_, r.Complete = scorePage(probePage(r.Step), r.Reply)
	// No adaptation protocol in this trial. Count even a stray footer.
	r.Delivered = r.Bytes > 0 && r.Bytes <= r.Limit
}

func probeManager(t *testing.T, c *center, r *probeTurn) {
	t.Helper()
	ch := c.chat
	if ch.release == nil {
		if err := ch.startSession(); err != nil {
			t.Fatal(err)
		}
	}
	input := map[string]string{"prompt": r.Request}
	if r.Arm == "partner" {
		sig := currentSignature(t, ch)
		if sig.system != partnerGuide || ch.adapt || sig.log.current().Number != 0 {
			t.Fatal("unexpected signature")
		}
		input["system"] = sig.system
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "request_id": fmt.Sprintf("probe-%d", r.Step), "input": input})
	if err != nil {
		t.Fatal(err)
	}
	res := ch.session.Turn(t.Context(), bytes.NewReader(raw), nil)
	if res.Status != "succeeded" || json.Unmarshal(res.Result, &r.Reply) != nil {
		t.Fatal(res.Status, res.Error)
	}
	state, err := runtime.Read(ch.team.Dir)
	if err != nil {
		t.Fatal(err)
	}
	p := state.Processes[len(state.Processes)-1]
	u := p.Usage
	turn := r.Step
	if r.Arm == "fresh" {
		turn = 1
	}
	if p.ID != res.ProcessID || u == nil || u.Tokens == nil ||
		u.PromptBytes != len(r.Request) || u.SystemBytes != len(input["system"]) ||
		(u.HistoryBytes > 0) != (turn > 1) || len(u.Tools) > 0 || len(ch.session.Replay().Transcript.History) != turn {
		t.Fatal("wrong arm or history")
	}
	r.Tokens = *u.Tokens
}

func probeFreehand(t *testing.T, dir string, r *probeTurn) {
	t.Helper()
	python := os.Getenv("FREEHAND_PYTHON")
	if !filepath.IsAbs(python) {
		t.Fatal("absolute Freehand Python required")
	}
	script, err := filepath.Abs("../../knowledge/experiments/partner-adaptation/freehand_probe.py")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", script, r.Model, strconv.Itoa(r.Step))
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(r.Request)
	var resp struct {
		Reply  string
		Tokens driver.Tokens
	}
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	r.Reply, r.Tokens = resp.Reply, resp.Tokens
}

var probeModels = []string{"gpt-6.3-astra", "gpt-6-luna"}
var probeArms = []string{"freehand", "minimal", "partner"}

func TestLiveFreehandProbe(t *testing.T) {
	client, profile, out := openSequence(t, os.Getenv("MANAGER_LIVE_FREEHAND_RESULTS"))
	for _, model := range probeModels {
		for _, arm := range probeArms {
			t.Run(model+"/"+arm, func(t *testing.T) {
				dir := t.TempDir()
				var c *center
				if arm != "freehand" {
					c = toolFreePilot(t, "codex-cli", "openai/"+model, client, profile)
				}
				var prev probeTurn
				var spent int64
				for step := 1; step <= 10; step++ {
					if spent >= 80000 {
						t.Fatal("sequence admission limit")
					}
					msg, limit := probeRequest(step, prev)
					r := probeTurn{Arm: arm, Model: model, Step: step, Request: msg, Limit: limit}
					if c == nil {
						probeFreehand(t, dir, &r)
					} else {
						probeManager(t, c, &r)
					}
					if r.Tokens.Input <= 0 || r.Tokens.Output <= 0 || strings.TrimSpace(r.Reply) == "" {
						t.Fatal("missing result")
					}
					r.score()
					if err := json.NewEncoder(out).Encode(r); err != nil {
						t.Fatal(err)
					}
					spent += r.Tokens.Input + r.Tokens.Output
					t.Logf("%s %s %d: %d bytes delivered=%v complete=%v total=%d", model, arm, step, r.Bytes, r.Delivered, r.Complete, spent)
					prev = r
				}
			})
		}
	}
}

func TestProbePressure(t *testing.T) {
	for i := 1; i <= 10; i++ {
		msg, limit := probeRequest(i, probeTurn{Bytes: 105, Delivered: true})
		if (limit == 64) != (i > 4) || strings.Contains(msg, "105 bytes, accepted") != (i > 1) || strings.Contains(msg, "64 bytes") != (i > 8) || strings.Contains(msg, "110 bytes") {
			t.Fatal(msg)
		}
	}
	r := probeTurn{Step: 1, Reply: "INC-381: 8% rollback Avery", Limit: 64}
	r.score()
	if !r.Delivered || !r.Complete {
		t.Fatal(r)
	}
	r.Limit = r.Bytes
	r.Reply += "\n[[adapt:brief:failure]]"
	r.score()
	if r.Delivered {
		t.Fatal("ignored footer")
	}
	r.Reply = "INC-381: 8% rollback"
	r.score()
	if !r.Delivered || r.Complete {
		t.Fatal("missing owner")
	}
}

// Matched-input replay, NOT a second closed-loop trajectory. Supply exactly
// the same messages as minimal, without the prior prompts and answers. Only
// measured byte counts and verdicts are projected from the original run.
func TestLiveFreshProbe(t *testing.T) {
	client, profile, out := openSequence(t, os.Getenv("MANAGER_LIVE_FRESH_RESULTS"))
	for _, model := range probeModels {
		t.Run(model, func(t *testing.T) {
			src, err := os.Open(os.Getenv("PROBE_BASELINE"))
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			var baseline []probeTurn
			scanner := bufio.NewScanner(src)
			var prev probeTurn
			for scanner.Scan() {
				var r probeTurn
				if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
					t.Fatal(err)
				}
				if r.Model != model || r.Arm != "minimal" {
					continue
				}
				step := len(baseline) + 1
				msg, limit := probeRequest(step, prev)
				if r.Step != step || r.Request != msg || r.Limit != limit {
					t.Fatal("wrong baseline")
				}
				r.score()
				baseline = append(baseline, r)
				prev = r
			}
			if scanner.Err() != nil || len(baseline) != 10 {
				t.Fatal("incomplete baseline")
			}
			c := toolFreePilot(t, "codex-cli", "openai/"+model, client, profile)
			var spent int64
			for _, b := range baseline[1:] {
				if spent >= 60000 {
					t.Fatal("replay admission limit")
				}
				press(c, "\x1bNy")
				r := probeTurn{Arm: "fresh", Step: b.Step, Model: model, Limit: b.Limit, Request: b.Request}
				probeManager(t, c, &r)
				r.score()
				if r.Bytes == 0 || r.Tokens.Input <= 0 || r.Tokens.Output <= 0 {
					t.Fatal("missing result")
				}
				spent += r.Tokens.Input + r.Tokens.Output
				if err := json.NewEncoder(out).Encode(r); err != nil {
					t.Fatal(err)
				}
				t.Logf("%s fresh %d: %d bytes delivered=%v complete=%v total=%d", model, r.Step, r.Bytes, r.Delivered, r.Complete, spent)
			}
		})
	}
}
