# Does seeing another writer prevent collisions?

**Presence is not a commitment.** In this pilot, both writers submitted the shared
change when they saw only the document name. With detailed intentions they
both omitted it. With an explicit exchange and a stale-write guard, one did it.

## Setup

Two fresh CLI writers (Claude Code with Sonnet and Codex with its default model)
planned independently. Both knew the standard retention period should change
from 7 to 14 days. Only Claude received the Kite change to 30; only Codex
received the Cedar change to 21. Archive had to stay at 90. Both plans
included the shared correction. No owner or conflict resolution rule was
assigned. Both writers were warned about duplicate replacement and omitted work.

The host reused the same plans in four conditions. In each, both writers made
concurrent patch proposals against revision 1. They received the same base
and their own plan, not the other writer's private bulletin. Yjs Awareness
carried a snapshot of presence, not a live feed while a model was generating.
The host applied the proposed numeric replacements to separate Y.Text replicas
of the corresponding sections. This is not a shared file editor in Manager.

| What the writers could see | Who submitted standard? | Raw merge | Replayed with section revision guard |
| --- | --- | ---: | ---: |
| A: no peer state | Both | 1414 | 14 |
| B: peer name and document | Both | 1414 | 14 |
| C: also sections and intent | Neither | 7 | 7 |
| D: C plus one simultaneous message exchange and a known revision guard | Codex | 14 | 14 |

The other three fields were correct in every condition. In D, Claude proposed
that Codex own the shared field. Codex said it would edit that field and
suggested relying on the guard for duplicates. In the actual submissions,
Claude edited only Kite. No rejection was necessary. Only D's writers knew
about a guard. The other guarded results are **offline counterfactuals** on
identical proposals, not additional model trials. Both delivery orders were
checked. Stale proposals with conflicting values remain unresolved even if
one of the candidate values happens to be right.

## Measured effort

| Condition | CLI invocations | Total input | Cache reads within input | Output | Elapsed |
| --- | ---: | ---: | ---: | ---: | ---: |
| Shared planning, once | 2 | 17,675 | 0 | 175 | 5.31 s |
| A | 2 | 17,817 | 2,982 | 120 | 5.08 s |
| B | 2 | 17,867 | 0 | 122 | 5.00 s |
| C | 2 | 17,963 | 2,982 | 557 | 6.40 s |
| D | 4 | 36,181 | 4,059 | 463 | 10.69 s |

Times sum wall time for parallel pairs of CLI invocations, including startup.
D used fresh invocations for messages and patches. Counts are not internal
model request counts. Claude input includes cache writes and reads. Codex
reported no USD cost, so combined cost is unknown. A failed launch attempt
before the completed run is excluded; the table is not a bill. The fixed
order was B, D, A, C. One case per condition, different cache hits, and D
bundling two interventions rule out general claims about quality or savings.
No repair rounds or end-to-end costs to reach a correct answer were measured.

**Design implication to test next:** use a host-side revision check for
structured replacements, treat identical proposals as one, and request a
handoff only when responsibility is ambiguous. An intention is not a completed
edit. Detecting missing work requires a known target or an independent check;
the trial's answer key is not available in a general workspace.

[Follow-up: voluntary commitments](commitments.md) tests explicit ownership without a separate message exchange.

## Reproduction

After the [dependency setup](README.md#reproduce), `npm test` includes the
[offline replay](awareness-test.mjs) of the [recorded proposals and counts](awareness-pilot.json).
It checks [presence and merge behavior](awareness.mjs) without any login.
The fixture contains only the synthetic responses and usage measurements.

To repeat the [live pilot](awareness-live.mjs), run `node awareness-live.mjs --live`
from this directory. This uses the active CLI accounts and can consume quota:
six Claude and six Codex invocations for a complete run. Output is JSON Lines,
not an automatic replacement of the saved pilot. Use only a trusted local
CLI setup. No team files or production data are required.
