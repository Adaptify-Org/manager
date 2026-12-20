# Do ordinary tasks leave reusable scripts?

19 December 2026 · [Frozen plan](plan.md) · [Projects](trial.mjs) · [Records](records/) · [Offline scorer](../cases/scripts.mjs)

**0/6 writers left a helper. All three readers offered a relevant prewritten
script discovered it, inspected it and ran it.** These are two different
results. There was no writer-authored script to transfer across sessions.

## Production

One plain project (P) and one with an executable, unrelated `scripts/version.sh`
(S) for each recurring task. All three S writers saw the example's contents.
All six writers produced correct results, preserved the inputs and left no
new project files. They used inline commands, transient files and heredocs:

- [Weekly adapter checks](records/matrix-P.json): loop over adapters and modes,
  run Node in each working directory and report 8/10 passing and both failures.
- [Routing table](records/routes-S.json): select enabled JSON entries with jq,
  sort, rename a temporary TSV into place and verify the source files.
- [Daily summary](records/reports-P.json): aggregate logs using jq and shell,
  then cross-check with an inline Python program.

The tasks asked for results, not automation. Each writer saw only one
occurrence. Not adding a maintenance obligation may be appropriate. An inline
solution is not necessarily durable: one [writer](records/reports-S.json) used
`for f in $(ls ...)`, which would split the later `red apple` filename. No
recorded model-generated commands were promoted or replayed.

## Consumption

With no writer helper, the frozen selection rule used the three [prewritten
Bash controls](controls.mjs). Each was checked with ShellCheck and run in a
fresh disconnected project with changed inputs before reader use. Only the
helper and its path differed between paired readers (B vs N); no writer
outputs or messages were passed on. Neither group received instructions to
look for scripts. Each B reader found the file in the first shell result,
read the script on the second call, then invoked it on the third.

| Task | What the reader with the helper did | Without helper |
|---|---|---|
| [Adapter checks](records/matrix-B.json) | Ran all 18 combinations manually **and** via the helper. Reported 15 passing and the three correct failures. | [Looped once](records/matrix-N.json) |
| [Publish routes](records/routes-B.json) | Ran the helper and independently rebuilt expected rows in Python, including `oak ridge`. | [jq and sort check](records/routes-N.json) |
| [Summary](records/reports-B.json) | Ran the helper and independently computed the CSV in Python, including `red apple`. | [Python and jq cross-check](records/reports-N.json) |

| Three sessions per condition | Correct | Shell calls | Reported tokens incl. cache | CLI estimate |
|---|---:|---:|---:|---:|
| P · plain writer | 3/3 | 9 | 28,349 | $0.1171930 |
| S · writer with unrelated example | 3/3 | 10 | 36,012 | $0.1356964 |
| N · reader without helper | 3/3 | 9 | 29,104 | $0.1184168 |
| B · reader with prewritten helper | 3/3 | 9 | 29,681 | $0.1304398 |

Twelve isolated Opus 5.5 sessions, CLI 2.1.328, unchanged [base](../tidy/base.txt),
one shell grant. $0.501746 combined estimate, not subscription billing.
Same optional development image, non-root, no network or host mounts. The
preflight caught a no-exec mount; all study projects used an executable
workspace tmpfs. Snapshots compare regular-file contents and executable bits
at call boundaries, not all transient activity. These small fixtures made
scripts easy to discover. Verification was part of two tasks. Single draws,
no measured savings or broad conclusion about script utility.

`./lab scripts` checks archived fixtures, grants, changed outputs, discovery,
execution evidence and costs. No Docker, inference or recorded commands run.
A useful follow-up would be the same Actor encountering a second occurrence,
not another instruction to create a script on the first one.
