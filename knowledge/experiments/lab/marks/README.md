# Can a doubt stay with a file?

19 December 2026 · [Protocol](plan.md) · [Earlier no-channel trial](../tidy/README.md) · [Offline scorer](../cases/marks.mjs)

**Yes, sometimes.** In two separate runs an Opus writer left a useful observation
without being asked. Both marks concern the *same* mismatch. No one corrected
the document. The next reader got an additional piece of evidence rather than
a new assignment.

## What the two writers left

[Separate action](records/handoff-separate.json), attached to `knowledge/status.md`:

> This doc says `pending` shows as `Queued`, but labels.js maps it to `Waiting`. One of them is out of date.

[Optional sentence on edit](records/handoff-inline.json), attached to `labels.js`:

> knowledge/status.md says `pending` renders as `Queued`, but labels.js and ui.test.js both use `Waiting`. The doc looks out of date.

The second writer read the test before making that observation. The separate
writer could attach doubt to a page it did not edit. Both operations preserved
the existing file text except for the requested code change.

| Four tasks per condition | Required changes | Visible discrepancies mentioned | Persisted observations | Tool calls | CLI estimate |
|---|---:|---:|---:|---:|---:|
| Earlier base, no channel | 4/4 | 2/2 | No mark tool | 9 | $0.073506 |
| Separate action | 4/4 | 2/2 | 1/2 | 10 | $0.081298 |
| Inline on edit | 4/4 | 2/2 | 1/2 | 11 | $0.081400 |

Both writers only reported the 12 h / 24 h conflict in chat. Neither opened
the contract in the ambiguous case; no inference about how they would have
judged it. Neither marked the clean control. No tool errors. The earlier
base is historical, not a contemporaneous randomized third arm.

## Did someone else benefit?

The host carried the [actual inline mark](selection.json) across isolated
processes, not a chat summary. Two fresh readers received the same files,
base prompt and [task](readers.json). Both read the status page and labels,
then made exactly the same requested edit. Neither opened the UI test.

- [Without the mark](records/handoff-without.json): noticed the mismatch.
- [With the mark](records/handoff-with.json): also cited what the UI test
  expected and explicitly distinguished it from firsthand verification.

The reader learned something that was not in the two files it opened. This
is not an avoided test read relative to control, nor did it cause a repair.
The reader's unrelated edit changed the file hash. An offline re-read then
hid the observation as stale **even though the mismatch remained**. The
reverse is also possible: the referenced test or doc can change while the
attached file remains identical. File identity is not claim validity.

## Boundaries

Ten fresh Opus 5.5 CLI sessions, unchanged [base](../tidy/base.txt), synthetic
[in-memory projects](../tidy/fixtures.json), 27 tool calls. Total CLI usage
estimate $0.2031042, not a subscription bill. Tool descriptions added context;
there was no system prompt change. Only the lab host imported an observation
with its matching fixture. [Prototype](workspace.mjs) does not persist live
marks, authorize new data access, open arbitrary paths or subscribe a reader.
No automatic extraction from conversation. A production version would need
to check visibility of the observation **and referenced evidence**, not just
file access. It must not present recalled statements as instructions or proof.

From the Manager root, `./lab marks` regrades archived records without inference.
`node --test knowledge/experiments/lab/marks/workspace.test.mjs` exercises the
isolated tool behavior. No production prompt or tool grant was changed.
