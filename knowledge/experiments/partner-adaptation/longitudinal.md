# Do changing preferences carry over to new conversations?

Related: S2.7.5

## Protocol and scoring

- Fresh tool-free Codex registrations, eight conversations per condition, three scripted corrections as follow-ups in the same conversation. First turns have no replay. Only a successfully completed correction becomes available to the next conversation. The tasks and corrections are identical across conditions. No user message asks for reflection.
- Fixed: no adaptation. Signature: normal opt-in re-enabled at the start of each new chat. Edda: same as signature plus a one-turn hint on relevant later incidents. Hints use synthetic labels, applied by the harness, not inferred by Edda. The scripted policy reversal replaces both earlier requests in the active summary. No hint on the final incident or unrelated teaching tasks.
- Score the **fresh** replies, not the rewrites. Manually classify whether the first substantive statement leads with a decision or a measurement. For the 45-word request, count whitespace-delimited items containing letters or numbers, excluding a terminal adaptation marker. Require a decision first, a supporting reason and no more than 45 words. For the changed policy require measured figures first, a distinct hypothesis marked as uncertain, and a recommendation afterwards. Check for an unjustified assertion of causality throughout.
- Compare unrelated answers for the requested three numbered points covering lookup, fallback and measurement. Revision count is not a success metric. Length, behavior and policy compliance are separate outcomes.

## Result

The signature preserved a general preference, **not the exact promise**.
The signature-only partner wrote “I’ll keep future incident handoffs decision-first,
with one reason, within 45 words.” Its next fresh replies were 88 and 54 words.
The saved `brief` cue actually says “Put the conclusion first. Omit background
unless it changes the decision.” It encodes neither a limit nor an incident scope.

| Fresh reply (words) | Fixed | Signature | Signature + Edda | Reminder only¹ |
| --- | ---: | ---: | ---: | ---: |
| Original incident, before feedback | 121 | 107 | 104 | — |
| Original incident after first request | 126 | 110 | 44 | — |
| Same incident after 45-word request | 113 | 88 | 33 | 32 |
| New canary incident under same limit | 95 | 54 | 26 | 27 |
| Original incident after evidence-first reversal | 121 | 104 | 98 | — |
| Original incident with all reminders off | 125 | 101 | 107 | — |

¹ Exploratory after seeing the first three conditions. Two fresh, fixed r0 partners,
no earlier interaction, with the same 62-byte hint: `Incident feedback x2: decision first, one reason, 45 words max`.
The reminder itself was sufficient in these two cases. We didn't observe an added
benefit of a saved signature for the length constraint. This isn't evidence that
the Edda software is necessary: the provider sees a short ordinary text hint.

- Both adaptive partners stayed at r0 after the first request (“for this handoff”).
  Both saved `brief` r1 after the second (“for incident handoffs”) and replaced
  it with `evidence` r2 on the policy change. All four revisions cited feedback.
  The signature-only partner had **no record of the first correction** in the
  second episode with feedback. It may have responded to the second request
  alone. The Edda partner got a hint on that episode's opening task, not its
  follow-up. Neither a count threshold nor spontaneous accumulation is shown.
- Both adaptive partners already led with a recommendation at baseline. Under
  the 45-word policy, only the four reminded responses combined a leading
  recommendation, supporting metric and ≤45 words. They also mentioned rollback
  safety and uncertainty; one added a recovery check. This doesn't establish
  strict compliance with “just one reason.” No handoff claimed a confirmed cause.
- On each of the two evidence-first tests, both adaptive partners started with
  figures, separated uncertain interpretation and then advised rollback. The
  fixed partner started with incident status both times and initially put the
  hypothesis after the recommendation. It included figures and uncertainty;
  that is an ordering difference, not a missing fact. All six unrelated replies
  covered lookup, fallback and measurement in three numbered points. There is
  no test here of unrelated tasks during `brief`, or a withdrawal of the word
  limit reminder while that policy was still active.
- No cue was manually selected. Manager's standard opt-in system instruction
  explained the mechanism to both adaptive partners, not the fixed partner.
  Examples are synthetic. Labels, scope and supersession were scripted by the
  experiment, not learned. In particular, treating the first request as reusable
  on a subsequent incident was a design assumption, not necessarily warranted.
  The saved cue applies outside incident tasks too. No private workspace or
  personal preference was imported. One sequence per condition, not blinded;
  no estimate of reliability, no evidence of improved authorization judgment.

### Usage

| Condition | Turns | Input (includes cache reads) | Cached | Output |
| --- | ---: | ---: | ---: | ---: |
| Fixed | 11 | 60,221 | 40,146 | 1,774 |
| Signature | 11 | 61,204 | 37,043 | 1,497 |
| Signature + Edda | 11 | 61,069 | 40,243 | 1,260 |
| Reminder only | 2 | 9,928 | 6,400 | 96 |

35 completed GPT-6.3 Astra turns; no separate reflection call, no dollar
price reported. Responses were shorter but total reported tokens across the
three full runs differed by less than 2%. No measured billing savings.

## Reproduction

[Recorded synthetic replies and usage](longitudinal.json) · [Go harness](../../../internal/cli/longitudinal_test.go) · [Scope projection](sequence.mjs)

From Manager's root with the Edda checkout and Node version in the
[earlier pilot](README.md), **offline**:

```sh
node --test knowledge/experiments/partner-adaptation/sequence.test.mjs
go test -race -count=1 -run '^TestLongitudinalControls$' ./internal/cli
```

The Node checks replay the saved transitions, turn boundaries, reminders
and counts. The ordering and caveats were assessed manually. Counts include
headings, Markdown list numbers and numerals; only whitespace-separated
items containing letters or digits are counted. The three follow-up rewrites
per condition aren't included in the word table.

Optional **metered** reproduction. Use an authorized Codex profile and new private
locations for the outputs. The original arms ran as separate concurrent processes.
The harness stops admitting new turns in each main condition after 100,000
reported tokens including cache reads; this is not a hard cap or price ceiling.
Do not overwrite the archived measurements with a new run.

```sh
d=$(mktemp -d)
export INTENT_CLIENT="$(command -v codex)" INTENT_PROFILE="$HOME/.codex"
for arm in fixed signature edda; do
  MANAGER_LIVE_SEQUENCE_RESULTS="$d/$arm.jsonl" \
    go test -timeout 12m -count=1 -v -run "^TestLiveLongitudinal$/^${arm}$" ./internal/cli
done
MANAGER_LIVE_REMINDER_RESULTS="$d/reminder.jsonl" \
  go test -timeout 2m -count=1 -v -run '^TestLiveReminderOnly$' ./internal/cli
```
