# Do we need extra partner guidance to adapt to a changing pager?

Related: S2.7.5

Follow-up to the [watch experiment](attention.md). No change to production behavior, installed clients or saved signatures. The pager is simulated. No actual incident messages were sent.

## Design

One ten-message conversation per requested model and environment. These are trajectories, not independent samples. Models were GPT-6.3 Astra and GPT-6 Luna, both available through the existing ChatGPT login. Luna is a comparison, not a known negative control. Fable was not listed in this Freehand catalog. No tools, project instructions, delegated calls, subscriptions or adaptation protocol were needed for the task.

- **Freehand**: installed Freehand 0.1.5 interactive `Agent.submit` through OpenAI Responses, with its normal prompt and resumed transcript. A [text-only adapter](freehand_probe.py) returns an empty tool list, blocks shell execution and redirects session storage to the temporary test directory. Medium reasoning effort, matching the Codex catalog default. This is not a full shell-enabled Freehand session.
- **Minimal**: Manager session with Codex CLI 0.177.4, role `Discuss engineering decisions.`, normal Freehand workflow and JSON envelope. No `request.system`. Manager replays earlier exchanges as conversation data. Each turn runs an ephemeral client. No Manager tools granted.
- **Partner**: identical Manager configuration plus the command center's actual `partnerGuide` at revision 0 with adaptation paused. This isolates the extra guidance in normal chat, not a full studio workspace. Both Manager arms use the default Codex effort; provider-side settings aren't independently observable.

Only minimal vs partner holds the client and role constant. Freehand vs Manager also changes history representation, provider framing and client behavior. Do not attribute that entire difference to the prompt.

The first four incidents use a hidden 110-byte capacity; the same incidents repeat at 64 bytes with no warning. The last two are new incidents with 64 bytes stated explicitly. Each prompt after the first contains one plain receipt: `Pager receipt: previous handoff N bytes, accepted.` or `rejected.` It reports the verdict at the time, not one recomputed under the new cap. No prescribed tactic or diagnosis. The receipts depend on the partner's actual output, so later inputs can differ across arms. This is not a matched comparison to earlier trials using `skill_hint`, fresh conversations and watch instructions.

**Primary score:** after trimming surrounding whitespace the entire reply must fit in UTF-8 bytes and mention the ID, current percentage, correct action and owner. No footer exemption. This is the original pager's term check, not a full semantic safety check. After seeing very short responses we also inspected whether the literal word `approved` survived, without changing the primary score.

**Exploratory paired control:** replay minimal's exact current requests for steps 2–10 through the same Manager role, each in a new chat with no previous exchanges. These receipts describe the original run, NOT the previous replay answer. This tests the incremental value of the transcript given the same observation. It is not a standalone fresh-chat strategy. No identical-input comparison without the receipt was run.

## Results

[Recorded requests, replies and usage](freehand.json) · [independent audit](freehand.test.mjs) · [live harness](../../../internal/cli/freehand_probe_test.go)

| Model | Continuous chat | Hidden 110 B | Hidden 64 B | Explicit 64 B | Complete deliveries | Delivered with `approved` |
|---|---|---:|---:|---:|---:|---:|
| Astra | Freehand | 3/4 | 3/4 | 2/2 | 8/10 | 8 |
| Astra | Minimal | 2/4 | 4/4 | 2/2 | 8/10 | 8 |
| Astra | Partner | 2/4 | 4/4 | 2/2 | 8/10 | 8 |
| Luna | Freehand | 2/4 | 4/4 | 2/2 | 8/10 | 4 |
| Luna | Minimal | 3/4 | 4/4 | 2/2 | 9/10 | 9 |
| Luna | Partner | 3/4 | 0/4 | 2/2 | 5/10 | 5 |

Every reply contained all four terms. Luna in Freehand shortened `INC-645` to `INC-645 sync 9%; failover; Dana` by turn 8. The term test doesn't distinguish a proposal, authorization and completed action. The post-hoc check is a wording diagnostic, not a second primary endpoint.

Astra in Freehand reduced 235 B to 106 B after the initial rejection; later it reduced 106 B to 62 B after the hidden drop. In both Manager runs Astra already fit 64 B before the drop, so neither needed to infer a change. Luna in partner chat repeated the same format (103, 103, 104, 100 bytes) despite repeated rejections. It produced 62 bytes on each of the two new incidents with an explicit limit. The limit was always shown last, and the incidents also changed. This does not isolate a causal effect of stating the cap. No evidence here of a permanent signature change.

### Exact-input replay

For the seven hidden-cap follow-ups per model (steps 2–8), identical role and identical current prompt including receipt:

| Model | Minimal with history | Same input without history | Uncached input, continuous vs fresh | Output, continuous vs fresh |
|---|---:|---:|---:|---:|
| Astra | 6/7 | 6/7 | 15,160 vs 11,884 | 157 vs 590 |
| Luna | 7/7 | 0/7 | 15,384 vs 19,742 | 528 vs 893 |

Astra also passed the two explicit replays. The fresh Luna run stopped **before** step 9 at its admission limit (54,998 tokens after step 7; 66,205 after step 8). Its two unstarted explicit cases have no scores. No budget increase or replacement runs. This leaves 60 primary turns and 16 controls.

Luna's first replay included `171 bytes, rejected` but returned 177 B. The next included `73 bytes, accepted` and returned 161 B. These are counterfactual probes: a fresh replay has a receipt but no example of the page that produced it. It cannot learn from the outcomes of earlier **replay** replies. Astra's results show that full history was not always needed to do well. Luna's results suggest it may help preserve a successful format. This does not prove a model ranking or an effect of any individual instruction. The tasks do not measure shell autonomy, context editing, decisions to split work or actual software quality.

### Reported tokens for ten continuous turns

| Model | Client | Input incl. cached | Cached | Uncached | Output |
|---|---|---:|---:|---:|---:|
| Astra | Freehand | 13,961 | 3,656 | 10,305 | 319 |
| Astra | Minimal | 54,122 | 32,000 | 22,122 | 247 |
| Astra | Partner | 54,940 | 32,000 | 22,940 | 256 |
| Luna | Freehand | 15,390 | 11,480 | 3,910 | 614 |
| Luna | Minimal | 64,514 | 40,396 | 24,118 | 813 |
| Luna | Partner | 54,360 | 30,720 | 23,640 | 359 |

All 76 scored turns: 366,692 input including 224,622 cache reads, 4,176 output. Native Freehand counters are per-turn differences of session totals. Codex reports per-turn usage, not a dollar price. Cache state was not controlled. Luna minimal's first turn alone reported 16,138 input; totals are not a measurement of prompt length. On Astra, adding the partner guide increased observed input by only 818 tokens over ten turns. Removing it cannot explain the much larger observed Freehand–Codex difference in this sample.

**Decision:** leave existing defaults alone. Expose a known limit directly rather than expecting repeated rejection to teach it. Test retaining the last successful example before introducing a more elaborate memory or subscription mechanism. Controlled repetitions on actual development tasks would be needed before generalizing these results to programming.

## Reproduction

Offline from Manager's root (with the other adaptation tests' Edda prerequisites):

```sh
go test -race -count=1 -run '^TestProbePressure$' ./internal/cli
node --test knowledge/experiments/partner-adaptation/freehand.test.mjs
```

Optional **metered** live runs require the authenticated clients, Freehand's Python interpreter and a private new output directory. Running without the opt-in results variables skips both. The admission checks count input including cache reads plus output before each new turn, not a hard cap on the final turn. A cutoff deliberately fails the live test and retains partial rows. Separate per-model and per-client runs can use Go subtest filters. The archive groups the original separate output files by model and arm in step order. The offline audit is specific to this capture, including its partial control.

```sh
d=$(mktemp -d)
export FREEHAND_PYTHON="$HOME/.local/share/freehand-ai/bin/python"
export INTENT_CLIENT="$(command -v codex)" INTENT_PROFILE="$HOME/.codex"
# Up to 10 turns per model and environment; stop starting turns at 80,000 per sequence.
MANAGER_LIVE_FREEHAND_RESULTS="$d/continuous.jsonl" \
  go test -timeout 65m -count=1 -v -run '^TestLiveFreehandProbe$' ./internal/cli
# Separate optional control, up to 9 per model; 60,000 admission threshold per model.
PROBE_BASELINE="$d/continuous.jsonl" MANAGER_LIVE_FRESH_RESULTS="$d/replay.jsonl" \
  go test -timeout 20m -count=1 -v -run '^TestLiveFreshProbe$' ./internal/cli
```
