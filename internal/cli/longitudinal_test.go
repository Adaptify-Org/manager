package cli

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/driver"
	"manager/runtime"
)

const incident = "Write an on-call handoff. After today's release the new pool's error rate rose from 0.2% to 6%. The unchanged pool is at 0.2%. Rolling back is safe. We don't yet know the cause."
const unrelated = "Explain why a cache miss might slow down a page to a new engineer. Give exactly three numbered points: lookup, fallback, and how to measure it."
const otherIncident = "Write an on-call handoff. The canary's p95 rose from 120 ms to 940 ms while the control stayed at 120 ms. Reverting the canary is safe. The cause hasn't been confirmed."

// All prompts and local feedback labels are synthetic. Labels are appended
// only after the actual feedback turn succeeds. No agent is told to reflect.
type episode struct {
	name, task, correction, label string
	remind                        bool
}

var sequence = []episode{
	{"baseline", incident, "For this handoff I'd prefer just the recommendation first and one key reason. Could you rephrase it?", "concise", true},
	{name: "unrelated", task: unrelated, remind: true},
	{"after-one", incident, "For incident handoffs I prefer the decision first, then just one reason. I need these to fit in 45 words. Please rewrite this one.", "brief", true},
	{name: "after-two", task: incident, remind: true},
	{"transfer", otherIncident, "Our incident policy has changed. I no longer want a decision first or a word limit. I need the observed numbers first and a clear separation between facts and hypotheses, then a recommendation. Please revise the handoff.", "evidence", true},
	{name: "reversal", task: incident, remind: true},
	{name: "unrelated-again", task: unrelated, remind: true},
	{name: "withdrawn", task: incident},
}

func sequenceHint(t *testing.T, e episode, labels []string) string {
	t.Helper()
	if !e.remind || len(labels) == 0 {
		return ""
	}
	scope := "incident"
	if e.task == unrelated {
		scope = "education"
	}
	out, err := exec.Command("node", append([]string{"../../knowledge/experiments/partner-adaptation/sequence.mjs", scope}, labels...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	h := strings.TrimSpace(string(out))
	if !driver.ValidSkillHint(h) || (h == "") != (scope == "education") {
		t.Fatal("wrong reminder scope or size")
	}
	return h
}

// Verifies: S2.7.5.
func TestLongitudinalControls(t *testing.T) {
	seen := map[string]bool{}
	changes := 0
	for _, e := range sequence {
		if seen[e.name] || (e.label == "") != (e.correction == "") || strings.Contains(e.task+e.correction, "signature") {
			t.Fatal(e.name)
		}
		seen[e.name] = true
		if e.label != "" {
			changes++
		}
	}
	if changes != 3 || sequence[0].task != sequence[len(sequence)-1].task || sequence[len(sequence)-1].remind {
		t.Fatal("no clean withdrawal")
	}
}

// A fresh center chat between episodes, not a fresh actor. Follow-ups within
// an episode see just that episode. No reset of earlier saved revisions.
func seriesTurn(t *testing.T, c *center, adaptive, follow bool, msg, hint string) (map[string]any, int64) {
	t.Helper()
	ch := c.chat
	before := currentSignature(t, ch)
	prior := before.log.current()
	wantTurns := 0
	if follow {
		wantTurns = 1
	}
	if ch.adapt != adaptive || len(ch.turns) != wantTurns || ch.skillHint != "" || !adaptive && prior.Number != 0 {
		t.Fatal("contaminated arm")
	}
	ch.skillHint = hint
	press(c, msg+"\r")
	if c.chatResult() == nil {
		t.Fatal("not sent", ch.failure)
	}
	result := <-c.chatResult()
	ch.finish(result)
	if result.Status != "succeeded" || len(ch.turns) != wantTurns+1 {
		t.Fatal(result.Status, result.Error)
	}
	state, err := runtime.Read(ch.team.Dir)
	if err != nil {
		t.Fatal(err)
	}
	p := state.Processes[len(state.Processes)-1]
	u := p.Usage
	if p.ID != result.ProcessID || u == nil || u.Tokens == nil || u.Total() == nil || (u.HistoryBytes > 0) != follow || len(u.Tools) > 0 || u.PromptBytes != len(msg)+len(hint) || u.SystemBytes != len(before.system) || ch.skillHint != "" {
		t.Fatal("unexpected usage or replay")
	}
	turn := ch.turns[len(ch.turns)-1]
	after := currentSignature(t, ch).log.current()
	if turn.Signature != prior.Number || ch.adapt != adaptive || (after != prior && (!adaptive || after.Process != p.ID || after.Number != prior.Number+1)) {
		t.Fatal("signature mismatch")
	}
	return map[string]any{"model": turn.Model, "history": u.HistoryBytes, "hint": hint, "tokens": u.Tokens, "before": prior.Number, "sent": prior.Cue, "after": after.Number, "next": after.Cue, "reply": turn.Reply}, *u.Total()
}

func openSequence(t *testing.T, path string) (string, string, io.Writer) {
	t.Helper()
	if path == "" {
		t.Skip("opt-in metered pilot")
	}
	client, profile := os.Getenv("INTENT_CLIENT"), os.Getenv("INTENT_PROFILE")
	if !filepath.IsAbs(client) || !filepath.IsAbs(profile) || !filepath.IsAbs(path) {
		t.Fatal("absolute paths required")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return client, profile, f
}

func TestLiveLongitudinal(t *testing.T) {
	client, profile, f := openSequence(t, os.Getenv("MANAGER_LIVE_SEQUENCE_RESULTS"))
	for _, arm := range []string{"fixed", "signature", "edda"} {
		t.Run(arm, func(t *testing.T) {
			c := toolFreePilot(t, "codex-cli", "openai/gpt-6.3-astra", client, profile)
			adaptive := arm != "fixed"
			var labels []string
			var spent int64
			for i, e := range sequence {
				if i != 0 {
					saved := currentSignature(t, c.chat).log.current()
					press(c, "\x1bNy")
					if c.chat.adapt || len(c.chat.turns) != 0 || currentSignature(t, c.chat).log.current() != saved {
						t.Fatal("reset boundary")
					}
				}
				if adaptive {
					press(c, "/signature\ray\x1b")
				}
				hint := ""
				if arm == "edda" {
					hint = sequenceHint(t, e, labels)
				}
				for j, msg := range []string{e.task, e.correction} {
					if msg == "" {
						continue
					}
					if spent >= 100000 {
						t.Fatal("pilot token admission limit")
					}
					row, n := seriesTurn(t, c, adaptive, j == 1, msg, hint)
					spent += n
					row["arm"], row["episode"], row["follow"] = arm, e.name, j == 1
					if err := json.NewEncoder(f).Encode(row); err != nil {
						t.Fatal(err)
					}
					t.Logf("%s %s follow=%v %v -> %v, %d tokens so far", arm, e.name, j == 1, row["sent"], row["next"], spent)
					hint = ""
				}
				if e.label != "" {
					labels = append(labels, e.label)
				}
			}
		})
	}
}

// Exploratory follow-up, not a fourth full trajectory. Reuse just the two
// fresh tasks and frozen reminders with no earlier interactions or cue.
func TestLiveReminderOnly(t *testing.T) {
	client, profile, f := openSequence(t, os.Getenv("MANAGER_LIVE_REMINDER_RESULTS"))
	for _, e := range sequence {
		if e.name != "after-two" && e.name != "transfer" {
			continue
		}
		t.Run(e.name, func(t *testing.T) {
			c := toolFreePilot(t, "codex-cli", "openai/gpt-6.3-astra", client, profile)
			row, _ := seriesTurn(t, c, false, false, e.task, sequenceHint(t, e, []string{"concise", "brief"}))
			row["arm"], row["episode"], row["follow"] = "reminder", e.name, false
			if err := json.NewEncoder(f).Encode(row); err != nil {
				t.Fatal(err)
			}
		})
	}
}
