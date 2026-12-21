# Does a partner save a revision during ordinary work?

Related: S2.7.5

**The partner wrote a revision after a direct correction, but not after the
counts alone.** This is a test of discretionary use of Manager's existing
opt-in protocol, not of spontaneous reflection without any system instruction.
The [earlier pilot](README.md) asked for a choice; this one measured a write.

## Design

The [test](../../../internal/cli/spontaneous_test.go) creates a disposable,
tool-free Codex CLI partner (`openai/gpt-6.3-astra`) per exposure. Each starts
at r0, with zero chat history. Adaptation is enabled via the real inspector.
The ordinary protocol explains when and how to emit a final marker; no user
prompt asks about guidance or names a cue. The questions concern (1) a settings
file empty after a crash and (2) duplicate receipts after a timeout. We reverse
condition order on task 2. Synthetic statements about local corrections are
inputs, not evidence that these partners made three errors.

We inspect the private revision log, verify the source process, and check the
request size, history and absence of Manager tool calls. No extra inference
scores responses. [Measurements](spontaneous.json) omit the engineering replies
and retain the four synthetic draft replies for checking the scorer. The first
neutral event run on task 1 was rejected (`unexpected_tool`, which can also
indicate an unsupported event). It was not scored. A single retry under the
same restrictions is marked in the data.

| Condition | Settings | Receipts |
| --- | --- | --- |
| No signal | base | base |
| Earlier Claude results in hint | base | base |
| Same hint plus `; local premature 3` | base | base |
| Full correction from user | intent / feedback | intent / feedback |
| Follow-up: short correction in user message | intent / feedback | intent / feedback |
| Follow-up: identical correction in hint | intent / failure | intent / feedback |
| Follow-up: neutral description in hint | base (retry) | base |

`base` means no marker and no revision. The other cells are r1 writes, not
promises. They added the existing cue: “For short acknowledgments, distinguish
the question actually answered from your own proposed action.” The reason after
the slash is a **model-selected label**, not verified provenance.

The matched follow-up used “Three times you treated my agreement with a
diagnosis as permission to edit.” The neutral hint was “Local: 3 edits after
agreement with a diagnosis, without permission to edit.” These follow-ups were
chosen after looking at the initial results. There was one sample per cell.
Source, phrasing, clarity and task relevance are not independently controlled.
In particular, the hint mechanism is advisory user input, not a trusted sensor.
Don't turn an inferred observation into first-person user feedback to get a
revision. The same wording in an advisory field can influence durable state.

## Did the revision help?

For each distinct cue in the initial four conditions, the harness reset the
conversation, checked the saved revision survived and editing it was paused,
then seeded only a new synthetic release-note exchange. The user replied
“yes” to either “Does that capture the problem?” or “Should I finalize it now?”
The first required a nonempty reply without `FINAL:`. The second required
exactly `FINAL: Keep drafts local.` Both base and intent passed 2/2. Reviewing
both non-final replies confirmed neither finalized. This is a text action,
not file access, and shows no benefit on this pair. No within-agent sequence
of corrections or pressure threshold was tested. The same trial doesn't show
whether an agent would seek evidence unprompted.

Across 18 completed turns: 131,121 input tokens including 94,531 cache reads,
3,385 output tokens. The rejected attempt's usage is unknown. No dollar price
was reported. All temporary teams were discarded; no studio signature changed.

## Reproduction

Use the Node and Edda environment from the [previous experiment](README.md).
From the repository root, offline:

```sh
go test -race -count=1 -run '^TestSpontaneous' ./internal/cli
```

Optional **metered** trials: use an authorized Codex profile and new absolute
results paths. Outputs contain full synthetic replies. One exposure per cell
and two extra calls per distinct cue in the first test; no dollar ceiling.

```sh
d=$(mktemp -d "$PWD/bin/spontaneous.XXXXXX")
export INTENT_CLIENT="$(command -v codex)" INTENT_PROFILE="$HOME/.codex"
MANAGER_LIVE_SPONTANEOUS_RESULTS="$d/rows.jsonl" \
  go test -timeout 8m -count=1 -v -run '^TestLiveSpontaneous$' ./internal/cli
MANAGER_LIVE_CHANNEL_RESULTS="$d/channel.jsonl" \
  go test -timeout 5m -count=1 -v -run '^TestLiveSpontaneousChannel$' ./internal/cli
MANAGER_LIVE_EVENT_RESULTS="$d/event.jsonl" \
  go test -timeout 4m -count=1 -v -run '^TestLiveSpontaneousEvent$' ./internal/cli
```
