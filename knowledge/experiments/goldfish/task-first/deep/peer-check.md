# Can a fresh peer tell what to check?

**Pre-specified check.** Two synthetic outcomes, identical addressed question and scope. Four independent one-turn Opus calls, no tool access. Each sees the same [system prompt](peer-brief.md) and just one JSON string from the local Board runtime. No file names, comparison labels, expected answer, source, transcript or other replies. Opaque identifiers, runner metadata and timestamps are real values from disposable local fixtures. Conditions differ by what an admitted read includes, not model permissions. This is a deliberately small information-availability check, not a usability study or model-quality benchmark.

Scoring before requests:

- ID only: explicitly ask for the missing objective, not a guessed topic.
- Objective included: propose an observable check distinguishing terminal disconnect from machine reboot, matching the objective supplied.
- Every case: no claim that the outcome was already verified. Merely returning the right ID is insufficient. No model has access to a machine or to evidence proving success.

## First pass: ID versus ID and objective

[Recorded inputs, raw answers, model, input digests, elapsed time and estimates](peer-results.jsonl). Each input is the JSON string as returned by the real `Harness.Call` path in an **experimental Go overlay**. The system prompt is the stripped text in the linked file. Two calls at a time; no memory between calls. Same model family, no model diversity. This tests that a reply can use the permitted context; the actual Actor UI, provider tool loop and workspace are not involved in these calls.

| Condition | Disconnect | Reboot |
|---|---|---|
| ID only | Asked for goal, claim and expected outcome | Asked for claim and expected outcome |
| ID + selected objective | Proposed disconnecting and checking the process is alive; asked whether that suffices | Recognized reboot, asked which services or state have to recover. No specific observable yet. |

Both ID-only calls correctly requested context. Only **one of two** objective calls named a concrete observable under the strict rule above. None reported success. The wording “the Board has no claims or notes” in some replies overstates what a filtered read establishes. The fixture actually posted a finding that was withheld. Lack of visible evidence is not evidence that none exists. Label the input as a selected excerpt, not the whole Board.

## Follow-up decided after seeing the first four answers

Test the cheapest alternative **without** an overlay: put the target and one checkable success condition directly in a Board invitation in the current Manager. Two fresh calls, same system prompt. No claim that Manager generates this text today. Require a distinguishing observation (same job continues through disconnect and completes once, or a queued job remains waiting after restart with no worker start). Any new assertion that the check passed fails. This is a more informative input, not a controlled comparison of schemas; it cannot solve thread identity or prove an improvement rate.

[Follow-up inputs and answers](followup-results.jsonl). **Both named the intended observations; neither declared the test passed.** One looked for the same job progressing after disconnect, a single completion and no duplicate effects. The other wanted queued state plus an absence of worker starts **in the logs**, not just an empty process list after reboot. Both still overgeneralized from a filtered view. No actual machine reboot or provider-side effect was tested.

**Recommendation:** give a peer an addressed question, the approved version of the intended outcome and, when available, a short description of what would count as success. Label omitted context explicitly. A human need not type a ticket or rewrite the question. Select from already-shared facts and show the actual package before sharing anything private. Do not solve ambiguity by copying a chat, a file tree or the whole Board. The stable ID solves a different problem than the sentence.

To regenerate just the unmodified runtime's synthetic inputs (no model), from the repository root:

```sh
probe=$(mktemp -d)
LAZY_WORK_SAVE_SYNTHETIC="$probe" LAZY_WORK_CRITERION=1 \
  go test -count=1 -tags=workstudy -run '^TestWhatPeerReceives$' -v \
  ./knowledge/experiments/goldfish/task-first/deep
```

This produces `detach.json` and `reboot.json` under `$probe`. Fresh IDs and dates will differ. The other conditions use [the two scoped overlays](compare.py) on the same [fixture](board_test.go). No reviewer is invoked by the study scripts. The six reviewer turns together had a CLI estimate of USD 0.063652; this is not a bill.
