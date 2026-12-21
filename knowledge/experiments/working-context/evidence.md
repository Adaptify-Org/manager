# Which harness differences change behavior?

Freehand 0.1.5 vs Manager `f317130d4731c5`. This follows the [paired live engineering run](engineering.md). No runtime changes in this experiment. [Probe source](evidence.py) · [24 first decisions](evidence/matched.json) · [12 batching controls](evidence/batches.json) · [16 offline runs](evidence/faults-edits.json).

## Base prompt × progress guidance

A local server captured each installed binary’s first `-p` Chat Completions request, with shell access and empty test homes. The experiment extracted the two base system prompts, normalized the transcript location, and crossed each base with the **same** Manager/GoHand progress block, present or absent. Every arm used the same Manager tool schema, normalized path, synthetic user history and `gpt-6-luna` gateway. This isolates prompt differences rather than comparing all native defaults. The gateway may have its own settings; no seed was imposed. No proposed commands ran.

Each cell had one first reply per task. The six main tasks were a footer follow-up, discount fix, timeout comparison, eviction review, database discussion and ambiguous “fix it”. The discussion explicitly requested no file access. All four arms respected that constraint. The remaining five tasks elicited one shell call each. No arm asked which layout was meant before proposing a read-only inspection on the ambiguous task. This did not test a second decision or whether it would edit without permission.

| Base | Progress guidance | First tool response included public text | Input sum | Output sum |
|---|---|---:|---:|---:|
| Manager | on | 5/5 | 3,794 | 771 |
| Manager | off | 0/5 | 2,798 | 489 |
| Freehand | on | 5/5 | 4,574 | 789 |
| Freehand | off | 0/5 | 3,578 | 551 |

Sums include the discussion. Public text was scored as nonempty assistant content alongside a tool call. All 24 reported zero cached tokens. Guidance added 166 input tokens per request. Manager’s base used 130 fewer input tokens at fixed guidance in this setup. These are first requests, not a billing estimate or a measure of coding quality. Both installed interactive shells normally include guidance. The headless Freehand default does not; the current Manager shell default does.

### Follow-up batching control

Several main trials used one shell call with multiple commands. To separate shell chaining from model batching, three two-file tasks allowed only `cat` with one filename per call and explicitly permitted multiple calls. Actual first responses containing both reads:

| Base | Guidance on | Guidance off |
|---|---:|---:|
| Manager | 1/3 | 2/3 |
| Freehand | 0/3 | 2/3 |

The 12 follow-ups reproduced the progress split (6/6 vs 0/6), but did **not** show a stable batching advantage. The task was chosen after seeing the main trials, and two prompts reuse tasks from that set. One call per cell and possible gateway correlations rule out strong generalizations. The previous 6 vs 9 requests are an observation, not an explanation or a performance guarantee.

## Failures after a real tool side effect

Offline fixture: a first provider decision appends a single line in a disposable directory. The next completion request fails once. A subsequent request would succeed. Counts exclude `/models`. The 429 fixture returned a generic error without `Retry-After`.

| Injected error | Freehand | Manager | Actual appended lines per harness |
|---|---|---|---:|
| HTTP 503 | recovered; 3 requests | stopped; 2 requests | 1 |
| HTTP 429 | stopped; 2 requests | stopped; 2 requests | 1 |
| HTTP 400 | stopped; 2 requests | stopped; 2 requests | 1 |

Freehand's retry contained exactly the same messages as the failed request, including the tool result. This demonstrates recovery **in this case**, not idempotence of arbitrary providers, retries after partial streaming, or shell calls. A failed Manager turn did not roll back the file write. Recommendation: evaluate one bounded retry for an explicit transient 503 before any response data. Do not retry commands or replay the turn.

## Working transcript edits

Each binary ran five synthetic three-turn sessions, resuming twice. A real shell tool edited the working copy. Scoring examined the roles and text on the next provider request, not the assistant's self-report. The edits did not touch the user's project. The current request remained visible in all ten runs; the fixture deliberately retained it.

| Proposed change | Freehand | Manager |
|---|---|---|
| Prune earlier exchanges and add an assistant summary | accepted | accepted |
| Keep only a verbatim excerpt of earlier tool output | accepted | accepted, marked excerpt |
| Replace the earlier output with a novel diagnostic under the tool role | accepted | retained original |
| Replace an earlier request with new text under the user role | accepted | retained original |
| Write malformed JSON | retained previous view | retained previous view |

The guards prevent a real change in attribution while allowing both compression cases. They do not prove all forms of useful editing work, or protect against an unrestricted shell that edits files elsewhere. Keep original user and tool attribution; prefer assistant summaries for interpretation.

## Reproduction

Run in the repo with `freehand` and the desired `manager` on PATH. The offline mode uses temporary directories, fake provider keys, local test endpoints and fixed test commands. The two optional live modes use the configured loopback gateway, sending only the normalized prompts, tool schema and synthetic tasks. **They can incur provider charges.** Live outcomes may differ.

```sh
probe=knowledge/experiments/working-context/evidence.py
out=$(mktemp -d)
python3 "$probe" "$out"
python3 "$probe" "$out" --live            # 24 calls
python3 "$probe" "$out" --live --batches  # 12 calls
```
