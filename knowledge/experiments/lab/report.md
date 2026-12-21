# Steward report 01 — what should a returning Actor notice?

18 December 2026 · [Lab](README.md) · [Steward interests](../../actors/steward.md)

**Decision:** Use explicit evidence links for the first view on return. Keep
unlinked changes inspectable. Do not wake an Actor on shared citations alone.
The lab checks detection, not a model's judgment or economic return.

## Controlled evidence

| Local experiment | Observed outcome | Checks | Median wall time |
|---|---|---:|---:|
| [Return](cases/return.mjs) | 2 of 3 relevant changes surfaced, 0 of 4 unrelated | 9/9 | 38.8 ms |
| [Discovery](cases/discovery.mjs) | 2 new notes cited the same source; 1 relevant, 1 unrelated | 3/3 | 40.6 ms |
| [Attention](cases/attention.mjs) | 7 of 48 historical replies fit; 0 watch changes in 16 optional turns | 3/3 | 33.5 ms |
| [Now](cases/now.mjs) | Before publication: 6 readable sources of 8 selected, 5 linked, unchanged returns quiet | 2/2 | 41.2 ms |

**Return.** Of seven synthetic changes, a new observation with no connection
to the Actor's interests was missed. Naming its exact path before it existed
raised coverage to 3/3 on the same fixture. That is an informed control, not
a general solution. Losing an intermediate note also flagged its broken path
to code. Unchanged returns did not repeat alerts.

**Discovery.** Of four new synthetic notes, the Actor had named none. Two
were relevant. Looking for a common citation recovered one and also surfaced
an irrelevant formatting note. The other useful note lacked a link and stayed
invisible to that filter. These are deliberately constructed examples, not
estimates of precision in production.

**Attention.** Recomputed historical byte limits from the [saved pager trial](../partner-adaptation/attention.md).
Four interrupted provider attempts were not among the 48 scored responses.
This is not new Actor inference. Neither this replay nor synthetic checks
establish whether an autonomous Actor would change what it cares about.

## Real checkout: publication and return

The Steward linked this report before it existed. Publishing it changed the
readable count from 6 to 7, and the linked count from 5 to 6. The first
`./lab now` identified exactly one linked appearance (local run `d9374b38`);
the next reported zero changes (`86f80d7a`). This was a real file and separate
processes but a deliberately created event, not another Actor acting on it.
The selected Opus verdict path was absent. Its absence is not a review result.

## Measurement and limits

Five fresh CLI launches per case, 20 total, identical metrics within each case.
Wall time includes starting Node and writing JSON, measured with Python
`perf_counter` around `./lab NAME --json`. The CLI's internal timers are
shorter. macOS arm64, Node 22.22.2, Edda `5603ee8`, Manager `9dbb6d9` plus
working-tree edits. Runner SHA-256 `63b04178aa6ad1a712272dfc78380962596966386f8f55b0ed630e61bdde3da1`.
No external inference or installations for these runs. This excludes the
assistant's development time, hardware and earlier provider usage.

Integration checks: one early symlink fixture was broken and failed the
expected error assertion. Corrected it, checked both valid and dangling links,
and reran: 4/4 passed. Deliberately failed starter cases stayed in their
temporary history without moving a successful checkpoint.

**Next question:** Can we discover relevant unlinked findings without making
people maintain reciprocal links? Test on separately labeled, unseen project
changes before proposing automatic notifications. No automatic wakeups here.

## Follow-up — can reciprocal search recover more citations?

Run `./lab links` or inspect the [case](cases/links.mjs). I compared 25 real
Manager experiment documents. Nineteen cited at least one other document in
this selection, giving 29 distinct directed citations. The ranker saw anonymous
IDs and prose with Markdown links and labels, code spans, tables and fenced
blocks removed. Each document's first 400 remaining characters supplied its
query. The scoring key came from the original Edda references.

| Method | Suggestions | Known citations recovered |
|---|---:|---:|
| First three other documents | 57 | 19/29 |
| Keep only pairs appearing in each other's first three | 26 | 13/29 |
| Ordinary ranking, same count per query as reciprocal | 26 | 13/29 |

**Decision:** don't require reciprocity. It showed no advantage over taking
fewer ordinary suggestions at the same per-query budget. That control was
added after seeing the first result; it borrows the reciprocal counts and is
not a standalone budget policy. Full candidate IDs and targets are in the
local `links` result. The repeat matched. Uncited notes can still be useful;
this tests recovery of existing citations, not voluntary discovery or live
Actor performance. No provider calls. Next test: a fixed budget selected
before ranking and a separate evaluation of useful *uncited* connections.

### Reading budget — exploratory reanalysis

Same saved [rankings](cases/links.mjs), local run `d02a178f`, no new model
calls. Count a source once if any suggestion recovers a known citation.

| Suggestions per source | Total shown | Citations recovered (of 29) | Sources with a hit (of 19) |
|---:|---:|---:|---:|
| 1 | 19 | 10 | 10 |
| 2 | 38 | 17 | 15 |
| 3 | 57 | 19 | 15 |

Two suggestions are a candidate default for the next trial, not a deployed
limit. The third slot added two citations but no first hits. This counts
items, not reading time or tokens. Freeze the budget before testing on new
material; judge uncited leads separately from citation recovery.

## Follow-up — can another reader reuse measured work?

[Board evidence reuse](reuse/README.md): 12 producer executions instead of 24
with no disagreements across six scripted visits. Commit-based reuse required
16 executions. Ignoring claim status alone led to 8 incorrect answers despite
matching code. This is measured probe reuse, not measured inference savings.

## Experiment 07 — what did the newest version leave out?

[Inbox readiness](conditions/README.md): a rule using the latest submission
matched 8 of 10 distinct inputs; using effective age and urgency matched all
10. The missing conditions were the prior deadline and a failed owner's
urgent delivery. Scripted replay of pinned tests, not a live reader trial.

## Experiment 08 — transfer to a fresh Codex Actor

[Protocol](transfer/protocol.md) · [exercise](transfer/exercise.txt) · [note](transfer/note.txt) · [Go oracle](transfer/probe.go.txt). Offline scoring: `./lab transfer`.
Two native/codex GPT-6.3-Astra sessions, baseline first. README only: 6/8
(missed D,H), 5624 input + 174 output, 8.05 s. Adding the Steward note:
8/8, 5733 input + 108 output, 5.48 s. Both reported 3200 cached input,
zero tool reports and no price. Both improvements involved inherited urgency.
One pair, not eight independent runs. Directly supplied evidence, no discovery
or tool savings measured. Steward authorship cost unknown. Compare with a
short raw source excerpt next, before attributing gains to reasoning quality.

## Passive discovery and active signals · 18 December 2026

[One public finding, different attention](signals/README.md): both Codex
sessions voluntarily searched Edda and read the code, scoring 8/8. The note
appeared in search but did not replace a source read. Separately, a matching
opt-in watch woke a waiting Manager client with one pointer. No other project
received it and no model was started by delivery. Watch choices were fixtures.

## Can the reader choose a future signal? · 18 December 2026

[Voluntary interest](follow/README.md): one Actor searched, answered and
left no watch. Stopped after one session. No downstream comparison, no
signal inferred from the search. Separately, a [retry finding](../../understanding/inbox-retries.md)
filled four known vocabulary gaps in a targeted offline check.

## Morning report — ten studies with Opus 5.5

[Full report, failures, economics and offline replay](morning/README.md).
Twenty fresh sessions. Both optional readers opened both verified pages;
neither skipped source verification. Review corrected one measured decision
on fresh cases. No voluntary subscriptions and no demonstrated economic return.

## Prompt nudge · 19 December 2026

[Shared environment wording](tidy/README.md): eight fresh Opus sessions,
four pairs of identical edits. Both prompts surfaced the two visible mismatches
in chat; neither left a correction or qualification in the project.

## Can doubt survive the conversation? · 19 December 2026

[File observations](marks/README.md): a separate action and an optional edit
field each preserved the same one of two visible discrepancies. A fresh reader
cited the earlier writer's test evidence without claiming firsthand confirmation.
Neither reader repaired the note. An unrelated edit invalidated the file hash,
not the doubt. No production change.

## Do Actors choose read/write when Bash is available? · 19 December 2026

[Three-arm trial](handles/README.md): 8/12 sessions offered `write` used it;
all renames used Bash. Every arm passed the five clear tasks and kept the
independent peer's change. Only the guarded writer was interrupted before
saving. No discrepancy was fixed in six opportunities, no clear cost win,
and one ambiguous tenant key makes the six-task ranking misleading.

## Can the host remember which version I saw? · 19 December 2026

[Compact reads and writes](views/README.md): 6/6 correct in each interface.
Submitted version characters on writes fell from 256 to 6, but compact took
26 calls versus 23. Both preview recipients reread. The extra calls came on
the UI task where a shell-only inspection supplied no guarded snapshot.
No observed cost saving. No runtime change.

## Is read enough without write? · 19 December 2026

[Read alone](readarm/README.md): 0/6 Actors used it when Bash was available
and there was no dedicated write. Both new arms completed all six tasks.
The extra tool added about 180 first-input tokens. Narrow shell substitutions
kept the intervening saves here, not a general concurrency guarantee.

## Passive context beside Bash · 19 December 2026

[Related paths](passive/README.md): 12 fresh Opus sessions, identical shell
grants including rg. Four hints, three followed by related prose. Controls
found the same notes: 4/5 evidence exposures, 6/6 correct in both arms. No
extra cleanup. The lab mechanism leaves pipes and redirects alone.

## How do Actors edit? · 19 December 2026

[Development shell](editkit/README.md): 22 of 26 earlier shell calls changing
project content used sed. In six fresh Alpine sessions, three changes used sed,
two used Python, and a conditional substitution correctly made no content
change. Both available JavaScript tests were run. No new model-facing tools.

## Do ordinary tasks leave reusable scripts? · 19 December 2026

[Script study](scripts/README.md): none of six writers left a helper, even
with an unrelated example. All three readers offered prewritten Bash helpers
found, inspected and ran them, but independently repeated the computations.
No writer-to-reader transfer or savings demonstrated.

## Does repetition lead to shared automation? · 19 December 2026

[Continuity trial](recurrence/README.md): 18 correct requests, no shared
helpers. Continuing conversations used 21 shell calls vs 30 fresh but sent
nearly the same amount of command text. A recurring check loop was submitted
verbatim; a fresh Actor deliberately kept a generator outside the project.

## Failed verification beside a Bash result · 19 December 2026

[Failure feedback](failure/README.md): all six failing reproductions in the
first study finished with successful shell status. Detecting the full Go
failure instead reached all three intended failing readers in the follow-up.
Both migration writers left the historical note alone. No demonstrated
improvement in maintenance or deployed change.
