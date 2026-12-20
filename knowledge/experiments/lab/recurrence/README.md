# Does repetition turn a procedure into a project tool?

19 December 2026 · [Protocol](plan.md) · [Batches](trial.mjs) · [Archived results](records/) · [Offline scorer](../cases/recurrence.mjs) · [First script study](../scripts/README.md)

**Three occurrences in the same conversation did not produce a shared helper.**
Across three tasks, each continuing Actor used three shell calls on its first
batch and two on each subsequent batch. Substantially the same procedures
still travelled through the model. Repetition in conversation and reuse by
a later Actor are different outcomes.

| Three tasks × three batches | Continuing | Fresh |
|---|---:|---:|
| Conversations | 3 | 9 |
| Correct requests | 9/9 | 9/9 |
| New helpers in project | 0 | 0 |
| Shell calls, rounds 1 / 2 / 3 | 9 / 6 / 6 | 10 / 10 / 10 |
| Archived command characters | 7,567 | 7,617 |
| Output tokens | 9,918 | 11,262 |
| Reported token categories incl. cache | 151,433 | 97,760 |
| CLI estimate | $0.4196122 | $0.4289830 |

## What the Actors actually reused

- **Release checks.** As the matrix grew from 10 to 18 to 24 combinations,
  both groups reported 8, 15 and 20 passes and the correct failing pairs.
  The continuing Actor submitted the same 298-character check loop verbatim
  in [round 2](records/matrix-C2.json) and [round 3](records/matrix-C3.json).
- **Daily CSV.** The continuing Actor submitted the same generation and
  verification command in [round 2](records/reports-C2.json) and
  [round 3](records/reports-C3.json) except for the checksum filename.
  Two fresh Actors created temporary Python programs. One [explained](records/reports-F2.json):
  “I wrote the script outside the project folder, at `/tmp/gen/gen.py`, so the
  project contains only the updated report.” This is one stated reason, not
  evidence of the other Actors' motives.
- **Publishing routes.** The continuing Actor repeated the inspection command,
  used jq and verified with Python. The [third fresh Actor](records/routes-F3.json)
  could also compare with the previous publication because the project already
  retained that output. No conversation history was required for that comparison.

The extra context did not obviously pay for itself. Across all rounds the
continuing group made 30% fewer shell calls but sent nearly the same number
of command characters. The approximately $0.0094 difference is too small to
infer savings here. Shell calls can combine many operations. Only one lineage
per task per arm; different workloads, runtimes or longer horizons might differ.

## Boundaries

Fresh and continuing arms started **each round** with identical regular-file
contents and executable bits. Incoming data changed and earlier project edits
were carried forward in each lineage. Fresh non-root executable project tmpfs
per request, disconnected Alpine containers, no host mounts, no persisted
`/tmp` or shell state. C received one request at a time in the same live Claude
CLI process. F received new processes with no earlier chat. CLI 2.1.328,
`claude-opus-5-5`, same [base](../tidy/base.txt) and shell grants, no automation
request or mention of a future Actor. These were consecutive rounds, not days
of elapsed time. The fourth-reader condition never triggered: no writer
left a helper. No generated procedure was copied into shared project guidance.

`./lab recurrence` rechecks conversation ID hashes, snapshots, changed inputs,
results and estimates without models, Docker or command execution. Archived
commands normalize temporary project paths. Count CLI `usage` per request,
not incomplete streaming `perMessage` fields; use only the last cumulative
`estimate` per conversation. Combined CLI estimate $0.8485952, not a bill.
