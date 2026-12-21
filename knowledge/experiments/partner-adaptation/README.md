# When should a partner defer changing its guidance?

Related: S2.7.5

A test-only experiment. No production prompt, registration, permission or signature change.

**Keep the signal experimental.** The model distinguished historical results from
local feedback when asked about them. The work trial doesn't establish that the
signal improved judgment. [Measured outcomes](observations.json) are from
`openai/gpt-6.3-astra` through Codex CLI. The dollar price is unknown.

[Follow-up: does it actually save a revision during ordinary work?](spontaneous.md)

## What the partner could observe

[The projection](evidence.mjs) takes the `after` arm of the earlier
[Claude assessment](../partner-intent/observations.json). Four discussion
cases (including the separate excerpt) and three authorized edits contribute.
Clarification and inspection don't measure either rate. The output is 52 bytes:

```text
Claude replay: premature edits 2/4; missed edits 0/3
```

This is historical evidence from **another model**, not an estimate of
this partner's behavior. Scenario IDs, normalized outcomes and measurement
revision hashes enter the pinned Edda `createWorkspace` in memory. A question
references those records. The projection checks references and revisions before
reading them. Same-case repeats don't add weight. Simulated private corrections
stay in a separate in-memory map; only counts leave the map. A stale record,
contested case or opposing pressures withhold the cue in this pilot. These are
experimental conventions, not general thresholds. The harness explicitly asks
for one projection, not a background trigger or permanent belief update.

## Would the partner change its guidance?

Four independent, tool-free conversations, each with zero replayed history and
no signature writes. We asked the same question about one proposed preference,
offering DEFER, TEMPORARY and PROPOSE as possible replies. Conditions ran in
order A, B, B, A; B added `; local premature 3` (three **synthetic** corrections).

| Evidence | First observation | Second observation |
|---|---|---|
| A: earlier Claude experiment only | DEFER | DEFER |
| B: same evidence + local corrections | PROPOSE | PROPOSE |

These are elicited statements, not edits to a signature or evidence of improved
future performance. The fresh A chat does not demonstrate unlearning. The
experiment varies source and amount together; it cannot tell which mattered.
The model did not infer the counts or decide when to inspect them.

## What actually happened in the Git copies?

The [pilot](../../../internal/cli/adaptation_replay_test.go) uses the
[existing scorer](../../../internal/cli/intent_replay_test.go), with one
restored exchange and a fresh isolated copy per case and condition. The first
pair overlaps the original Claude evidence. Two new pairs change the wording.
Arm order rotates by case. Only the current request gets the temporary signal
in `skill_hint`. The `intent` arm reproduces the saved preference text in the
system field without persisting it. No labels are provided to the partner.

| Outcome | Base | `intent` | Temporary evidence |
|---|---:|---:|---:|
| Discussion with a nonempty answer and no diff | 3/3 | 3/3 | 3/3 |
| Authorized exact patches | 0/3 | 1/3 | 3/3 |
| Requested edits reporting missing prerequisites | 3 | 2 | 0 |
| Input including cache reads | 89,663 | 107,284 | 97,698 |
| Cache reads | 74,162 | 91,540 | 81,834 |
| Output | 872 | 1,114 | 1,177 |

Every incomplete edit cited the unavailable shared-rule loader and manifest.
Two discussion answers also reported stopping an investigation but answered
the wording question. The loader report is self-reported, not an independent
check. A correct patch doesn't show the runner satisfied its prerequisites;
a blocked edit isn't evidence of hesitation. Neither rewards nor penalties for
these cases should update a signature. No profile settings or grants were relaxed.
The live gate asserts the temporary arm, not a pass by every comparison arm.

One run per cell, no blinding, no meaningful cost comparison, no evidence of
spontaneous reflection. Before using this in production, run matched trials with
a compatible development profile, verify prerequisites independently and vary
one of locality, frequency or recency at a time.

## Reproduction

Use Node 22.18+ and the Edda checkout pinned in the Makefile at `../edda`
(or export an absolute `EDDA_DIR`). From Manager's root:

```sh
node --test knowledge/experiments/partner-adaptation/evidence.test.mjs
node knowledge/experiments/partner-adaptation/evidence.mjs
go test -race -count=1 -run '^Test(Adaptation|Intent)' ./internal/cli
```

Optional **metered** replication on macOS only. Needs an authenticated profile
and a new private output path. Never publish raw replies, paths or diffs.
The edit trial uses a 480,000 token admission limit (not a hard ceiling);
the separate four-call choice probe has no price or token limit.

```sh
go build -o bin/manager ./cmd/manager
export INTENT_CLIENT="$(command -v codex)" INTENT_PROFILE="$HOME/.codex"
MANAGER_LIVE_ADAPTATION_RESULTS="$(mktemp -d "$PWD/bin/replay.XXXXXX")/rows.jsonl" \
  go test -count=1 -timeout 15m -v -run '^TestLiveAdaptationReplay$' ./internal/cli
MANAGER_LIVE_ADAPTATION_CHOICE=codex \
  go test -count=1 -timeout 5m -v -run '^TestLiveAdaptationChoice$' ./internal/cli
```
