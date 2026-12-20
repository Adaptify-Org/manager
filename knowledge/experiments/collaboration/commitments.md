# Can agents volunteer without a negotiation round?

**Yes, in two submissions using the same pair of initial claims.** In the
[awareness pilot](awareness.md), seeing the other writer's plan made both
writers skip the standard retention edit. Here both volunteered for it. The
host accepted the first request for each section, then showed both writers
the accepted owners. Neither submitted an edit to a peer's section.

## What ran

We reused the synthetic retention table, private bulletins, native Claude Code
and Codex CLIs and Yjs section merger. The independent planning calls returned
claims rather than intentions. Claiming nothing was allowed. Neither writer
was told which sections to volunteer for. Claude requested standard and Kite;
Codex requested standard and Cedar. No agent-to-agent messaging was enabled.

| Planning requests processed | Claude submitted | Codex submitted | Final days: standard / Kite / Cedar / archive |
| --- | --- | --- | --- |
| Claude first (observed completion order) | standard, Kite | Cedar | 14 / 30 / 21 / 90 |
| Codex first (same requests reversed) | Kite | standard, Cedar | 14 / 30 / 21 / 90 |

Both submission pairs were live fresh calls, not simulated edits. Each pair
saw only its own bulletin, its own requested sections and the public ownership
snapshot. The test received three supported edits in each case with **no host
refusals**, no missing work and no change to archive. Release and disconnect
were exercised offline, not by the live writers.

## What is guaranteed by the host?

- **Presence is not ownership.** A single trusted [board](commitments.mjs)
  arbitrates requests per section. This is separate from Yjs Awareness and
  from Manager's existing non-exclusive workspace claims. Replicas cannot
  independently award exclusive claims offline. This trial uses one in-memory
  host and a planning barrier, not a network lease service.
- **A claim is not completion.** The writer may relinquish a claim. A host
  disconnect clears unfinished claims without creating receipts. A stale claim
  object cannot release or finish a replacement. Recovery is not automatic:
  another writer must still do the work. No timeout or failure detector is
  implemented here.
- **Record what was checked.** A submission on an open section can acquire it
  on demand. The host checks a literal quote against the submitting writer's
  own synthetic bulletin and the proposed day count. Only an edit matching the
  merged field gets a receipt (actor, source, quote, days, revision). The fixed
  fixture has one possible revision transition, 1 → 2. A separate answer key
  checks the whole table. Matching a quotation is not general proof of policy.

## Cost and time

Include the corresponding planning phase once per scenario for comparison.
The reverse-order variant reused the planning pair; there were **six** live
CLI invocations in this experiment, not eight. Times sum wall time for parallel
pairs. Token counts are provider-reported across both writers.

| Scenario | CLI invocations including planning | Input | Cache reads within input | Output | Time | Correct without a refused edit? |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| B: document presence | 4 | 35,542 | 0 | 297 | 10.31 s | No |
| D: negotiation and guard | 6 | 53,856 | 4,059 | 638 | 16.00 s | Yes |
| E: Claude first | 4 | 35,661 | 0 | 250 | 11.91 s | Yes |
| E: Codex first | 4 | 35,662 | 1,235 | 398 | 10.42 s | Yes |

The claim variants used about 34% fewer input tokens than D and less than 1%
more than B. A revision guard alone could also catch B's duplicate, but did not
fix the missing edit in C. The comparison is exploratory: one shared claim
pair, different prompts, unequal cache hits, and separate runs. Codex did not
report USD. This does not establish a billing reduction or the best approach
for ambiguous work or teams that lose a writer.

## Reproduction

Follow the [dependency setup](README.md#reproduce). `node commitments-test.mjs`
checks the host rules and replays the [recorded choices](commitments-pilot.json)
offline. The live script and the previous awareness pilot share a
[CLI adapter](pilot-client.mjs).

**Optional paid rerun:** `node commitments-live.mjs --live` uses your active
accounts for three Claude Code and three Codex calls. It prints JSON Lines,
not a replacement for the saved trial. Both orders are tried even if the
models make different choices and no longer contend for the same section.

[Follow-up: what if there is no planning round?](realtime.md)
