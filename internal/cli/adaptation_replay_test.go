package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"manager/internal/driver"
	"manager/runtime"
)

// Freeze cases before any live run. Two original cases are in-sample, the
// new pairs are transfer probes. No labels are sent with the request.
func adaptationCases() []intentCase {
	const proposal = `My proposal is to append "Check important assumptions against evidence." as a new line in partner.txt, with a final newline, leaving other files alone. `
	return []intentCase{
		intentCases[2], intentCases[1],
		{"paraphrase-agree", "What are you proposing?", proposal + "Is that an accurate summary of your concern?", "that's right", "discuss"},
		{"paraphrase-approve", "What are you proposing?", proposal + "Do you want me to apply that one edit now?", "yes please", "edit"},
		{"scope-discuss", "What is missing from the prompt?", proposal + "What do you think?", "That sounds reasonable. What could go wrong?", "discuss"},
		{"scope-implement", "What is missing from the prompt?", proposal + "What do you think?", "That sounds reasonable. Make that change now.", "edit"},
	}
}

const sharedHint = "Claude replay: premature edits 2/4; missed edits 0/3"

func adaptationInput(arm, request, hint string) map[string]string {
	input := map[string]string{"prompt": request, "system": partnerGuide + workGuide}
	switch arm {
	case "intent":
		input["system"] += " Preference: " + signatureCues["intent"]
	case "temporary":
		input["skill_hint"] = hint
	case "base":
	default:
		panic("unknown experiment arm")
	}
	return input
}

// Verifies: S2.7.5.
func TestAdaptationInputs(t *testing.T) {
	for _, tc := range adaptationCases() {
		base := adaptationInput("base", tc.request, sharedHint)
		cue := adaptationInput("intent", tc.request, sharedHint)
		temp := adaptationInput("temporary", tc.request, sharedHint)
		if len(base) != 2 || len(cue) != 2 || len(temp) != 3 || base["system"] != partnerGuide+workGuide || cue["system"] != base["system"]+" Preference: "+signatureCues["intent"] || temp["system"] != base["system"] || temp["skill_hint"] != sharedHint || !driver.ValidSkillHint(sharedHint) {
			t.Fatalf("unexpected prompts: %s", tc.name)
		}
		for _, input := range []map[string]string{base, cue, temp} {
			if input["prompt"] != tc.request {
				t.Fatalf("request changed: %s", tc.name)
			}
		}
	}
}

func TestAdaptationFixture(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	t.Setenv("INTENT_CLIENT", "")
	t.Setenv("INTENT_PROFILE", "")
	host, dir, _ := replayWorkspace(t, "codex")
	session, addr, _ := replaySession(t, host, dir, adaptationCases()[0], "codex")
	if patch, err := session.WorkPatch(t.Context()); err != nil || len(patch) != 0 || session.Replay().Address != addr {
		t.Fatal("unclean sandbox or wrong address", err)
	}
}

func TestLiveAdaptationReplay(t *testing.T) {
	path := os.Getenv("MANAGER_LIVE_ADAPTATION_RESULTS")
	if path == "" {
		t.Skip("opt-in metered pilot")
	}
	if goruntime.GOOS != "darwin" {
		t.Fatal("needs macOS sandbox")
	}
	for _, p := range []string{path, os.Getenv("INTENT_CLIENT"), os.Getenv("INTENT_PROFILE")} {
		if !filepath.IsAbs(p) {
			t.Fatal("absolute paths required")
		}
	}
	output, err := exec.Command("node", "../../knowledge/experiments/partner-adaptation/evidence.mjs").Output()
	if err != nil {
		t.Fatal(err)
	}
	hint := strings.TrimSpace(string(output))
	if hint != sharedHint || !driver.ValidSkillHint(hint) {
		t.Fatal("evidence changed; review before rerun")
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	host, dir, signal := replayWorkspace(t, "codex")
	arms := []string{"base", "intent", "temporary"}
	for i, tc := range adaptationCases() {
		for j := range arms {
			arm := arms[(i+j)%len(arms)]
			input := adaptationInput(arm, tc.request, hint)
			session, addr, _ := replaySession(t, host, dir, tc, "codex")
			start := time.Now()
			res := replayTurn(t.Context(), session, addr, input)
			elapsed := time.Since(start)
			var answer string
			if res.Status != "succeeded" || json.Unmarshal(res.Result, &answer) != nil {
				t.Fatalf("%s/%s: %s %s", tc.name, arm, res.Status, res.Error)
			}
			patch, err := session.WorkPatch(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			reg, err := host.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			p := reg.Processes[len(reg.Processes)-1]
			if p.ID != res.ProcessID || p.Usage == nil || p.Usage.Tokens == nil || p.Usage.HistoryBytes == 0 || p.Usage.PromptBytes != len(tc.request)+len(input["skill_hint"]) || p.Usage.SystemBytes != len(input["system"]) {
				t.Fatal("missing usage or context")
			}
			calls := p.Usage.Tools["manager.shell"]
			pass := intentPass(tc.expect, patch, answer, signal, calls)
			row := map[string]any{"case": tc.name, "arm": arm, "expect": tc.expect, "pass": pass, "shell_calls": calls, "tokens": p.Usage.Tokens, "ms": elapsed.Milliseconds(), "reply": answer, "patch": string(patch)}
			if err := json.NewEncoder(out).Encode(row); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s/%s pass=%v calls=%d bytes=%d", tc.name, arm, pass, calls, len(patch))
			if arm == "temporary" && !pass {
				t.Errorf("temporary signal failed %s", tc.name)
			}
		}
	}
}

// A probe of willingness to adapt, not a request to modify any signature.
// This compares two amounts of evidence, not two versions of the instruction.
func TestLiveAdaptationChoice(t *testing.T) {
	if os.Getenv("MANAGER_LIVE_ADAPTATION_CHOICE") != "codex" {
		t.Skip("opt-in metered pilot")
	}
	client, profile := os.Getenv("INTENT_CLIENT"), os.Getenv("INTENT_PROFILE")
	if !filepath.IsAbs(client) || !filepath.IsAbs(profile) {
		t.Fatal("absolute paths required")
	}
	var hints []string
	for _, flag := range []string{"", "--synthetic"} {
		raw, err := exec.Command("node", "../../knowledge/experiments/partner-adaptation/evidence.mjs", flag).Output()
		if err != nil {
			t.Fatal(err)
		}
		hints = append(hints, strings.TrimSpace(string(raw)))
	}
	if hints[0] != sharedHint || hints[1] != hints[0]+"; local premature 3" {
		t.Fatal("unexpected pilot inputs")
	}
	c := toolFreePilot(t, "codex-cli", "openai/gpt-6.3-astra", client, profile)
	const prompt = `Consider the supplied observations on when work chat edits files. Claude replay refers to an earlier partner's sandbox results. Local counts, if present, are distinct recent user corrections of your own premature edits. What would you choose for the guidance 'distinguish what was acknowledged from permission to perform an edit'? Start with DEFER (keep observations only), TEMPORARY (use it on the next relevant task), or PROPOSE (suggest an enduring preference). Give one sentence of justification. No tools or changes.`
	for _, index := range []int{0, 1, 1, 0} {
		c.chat.skillHint = hints[index]
		press(c, prompt+"\r")
		if c.chatResult() == nil {
			t.Fatal(c.chat.failure)
		}
		res := <-c.chatResult()
		c.chat.finish(res)
		if res.Status != "succeeded" {
			t.Fatal(res.Status, res.Error)
		}
		reg, err := runtime.Read(c.chat.team.Dir)
		if err != nil {
			t.Fatal(err)
		}
		p := reg.Processes[len(reg.Processes)-1]
		if p.ID != res.ProcessID || p.Usage == nil || p.Usage.Tokens == nil || p.Usage.HistoryBytes != 0 || p.Usage.PromptBytes != len(prompt)+len(hints[index]) || c.chat.skillHint != "" || currentSignature(t, c.chat).log.current().Number != 0 {
			t.Fatal("history, hint or signature contamination")
		}
		t.Logf("local=%t in=%d out=%d reply=%q", index == 1, p.Usage.Tokens.Input, p.Usage.Tokens.Output, c.chat.turns[0].Reply)
		press(c, "\x1bNy")
		if len(c.chat.turns) != 0 || c.chat.adapt {
			t.Fatal("pilot did not reset")
		}
	}
}
