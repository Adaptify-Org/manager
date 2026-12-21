# Morning report — can a better environment save the next investigation?

Prepared for 19 December 2026 · measured 18 December, local time CET · Environment Steward

**Keep verified project knowledge easy to find. Do not start a subscription
because an Actor read a file.** Both readers with access to the published
notes opened both pages, then independently read all three relevant source
files. Neither the notes nor a notification avoided a source investigation.
The clearest positive result was narrower: a separate reviewer caught a
false statement that another Actor had already repeated.

## What ran

20 fresh Claude Opus 5.5 sessions (`claude-opus-5-5`, CLI 2.1.328, signed-in
Max profile), 44 reported turns and 24 completed read-only desk calls. No
live team changes. Two incident readers also had an optional lab-only follow
tool. No tools for authors, auditors or fixed-evidence readers. Isolated
working directories, no persistent session, shell, web, outside MCP or
conversation replay. This used Claude Code directly; it does not demonstrate
that a registered Manager Claude profile is authenticated.

The [plan](plan.md) predates the first request. The numbers below are research
questions, not ten independent randomized trials. Authorship came before scored
tasks. [Scoring and additions](scoring.md) distinguish pre-reader choices from
later controls. The tasks concern the **pinned** `9dbb6d9` Go implementation,
not uncommitted runtime edits. They measure engineering decisions, not merged
patches. Outcomes come from actual Go calls, not another model's grading.

## Ten investigations

| # | Question | Observation | Decision |
|---|---|---|---|
| 1 | Does a one-off reviewer follow a future issue? | [4 calls](records/once.json), including direct manual and code reads. No follow. | A search is not consent. |
| 2 | Does ongoing responsibility change that? | [3 calls](records/ongoing.json), same evidence and [incident](incident.txt), different role. No follow. | No voluntary comparison of downstream alerts was possible. Don't invent one. |
| 3 | Can yesterday's read surface a later contribution? | Both readers opened `board.go`. A single reverse-link slot found the right page on 4/4 same-topic prompts; first-by-ID 0/4. | Useful passive candidate when returning to the same subject. |
| 4 | What if the subject changes? | That same prior gave 0/4 after a switch; first-by-ID gave 4/4. Current-query Edda search gave 4/4 in each group. | Current question first. No evidence that adding the prior helped search. |
| 5 | Can a source-only summary help replay decisions? | Draft 7/8, automatic excerpt 5/8, full source 8/8. Draft reader repeated the false storage claim. | Include the helper implementation before trusting a summary. |
| 6 | Does it transfer to open questions? | Draft 8/8, automatic excerpt 7/8, full source 8/8. | A correct answer set does not establish a correct note. |
| 7 | Will an Actor find a contribution without being told? | [Passive](records/passive.json) opened both pages through search; [baseline](records/bare.json) lacked them. Both 8/8, both three code reads. | Discovery yes; no demonstrated avoided investigation. |
| 8 | What did a pointer change? | [Pointer](records/pointer.json) opened the linked note first, then both notes in total and all three source files. 8/8. | Changed order, not measured correctness or source reads. |
| 9 | How quickly can a previous observation go stale? | `OwnScope` changed for pending claims in both tested paths, 2/8 differences; absent, committed and retired states agreed. | Pin runtime phase as well as code; a displayed revision alone cannot prevent stale reuse. |
| 10 | Does independent review improve decisions? | On [fresh risks](fresh.txt), two drafts alone 7/8, plus independent corrections 8/8. The archive count changed from 1 to 5, confirmed by Go. | Review mattered in one consequential case. Don't claim a general effect from one pair. |

**Attention limits.** The two readers chose not to call `follow`; there is
no evidence about why. They read the same source, so [eight hand-labeled
queries](attention.json) are scored once, not twice. Two candidate pages and
distinct links make this a small, favorable diagnostic, not eight live returns.
With no slot the policy abstains. [Passive selection](return.mjs) never
subscribes either reader. Both opt-in routes remained empty. The pointer in
#8 was a **separate fixture**: an explicit `board.go` watch in the lab router,
confirmed via a waiting disposable Manager inbox. One ID and revision went to
a new session, not a notification to an actual subscriber. The other project
stayed empty; no worker started. The lab case replays the pointer, not a daemon.

## Fixed evidence: the important counterexample

Two batches of eight [replay](replay.txt) and [need](needs.txt) decisions.
Each cell is one fresh session. The same manual excerpt was provided within
its task. Scores are exact integers, not prose evaluations.

| Extra evidence | Replay | Needs | Exact | Reader CLI estimate, two sessions |
|---|---:|---:|---:|---:|
| None | invalid¹ | 7/8 | 7/16¹ | $0.101460 |
| Automated Edda-ranked code blocks | 5/8 | 7/8 | 12/16 | $0.056580 |
| Unreviewed Opus drafts | 7/8 | 8/8 | 15/16 | $0.050384 |
| Manually targeted code, post-hoc | 8/8 | 7/8 | 15/16 | $0.051724 |
| Four full Board files | 8/8 | 8/8 | 16/16 | $0.147716 |

¹ The [manual-only replay](records/replay-manual.json) failed the output
contract. Zero under the fixed rule, **not eight proven reasoning errors**.
Only parsed integers were retained; this submission cannot be re-parsed.
Do not use the manual comparison to claim a large accuracy lift.

[Automatic excerpts](excerpt.mjs) took whole blank-line-separated Go blocks
ranked by the entire question. They spent 1,360/1,370 bytes and 1,362/1,381
bytes respectively, mainly on definitions and focus code, not the decisive
logic. Targeted line selection after observing results tied the drafts, with
a different miss. This was an informed control, not a free, automated policy.
The drafts exceeded the requested 180 words; the experiment used their real
byte lengths. Full code used more context and was the only perfect arm here.

The reviewer saw all four source files and both drafts but no questions,
answers or grades. In contrast, the first writer saw `Inspect` but not its
`Focus` dependency. These are **not** tests of review versus simply supplying
better source coverage. The most useful corrections were independently checked:

- `Inspect` returns a copy through `Focus`; editing a returned slice element
  does not alter Board storage. The replay draft said the opposite and its
  reader answered H incorrectly. The two fresh readers both got the later
  storage questions right, even without the review in one case.
- Open answers persist in `Needs`, not only `Changes`. Resolution archives
  the question and its answers in `Notes`, plus one resolved mark. Only the
  latter advances replay. The first draft also overstated which kinds can
  ever enter notes. One question plus three answers produces **five** notes.
- A failed send is retryable, not guaranteed eventual delivery. After 128
  newer events the original fell outside replay; a refresh plus 128 retained
  events resulted in 129 send calls. Don't read the raw erratum's “only
  refresh” as suppressing subsequent events.

The raw [first](replay.draft.txt) and [second](needs.draft.txt) drafts and
[erratum](errata.draft.txt) are historical experimental data **with errors**,
not guidance. I published [watch recovery](../../../understanding/board-replay.md)
and [question archives](../../../understanding/board-needs.md) after checking
behavior. The later exercise targets the discovered hazards intentionally;
its two pages were written with those hazards known. No answer key or test
file was available through either Edda desk. The same eight fresh cases recur
in #7, #8 and #10 and must not be pooled as independent evidence.

## Investigation and cost

| Optional desk | Exact | Search | Full notes | Full Go files | Seconds | CLI estimate |
|---|---:|---:|---:|---:|---:|---:|
| Manual + code available | 8/8 | 2 | 0 | 3 | 16.74 | $0.115689 |
| Also two published notes | 8/8 | 1 | 2 | 3 | 13.86 | $0.104011 |
| Same + pointer | 8/8 | 1 | 2 | 3 | 13.04 | $0.114733 |

All sessions combined: **$1.231344 CLI estimate**, 230.97 s summed elapsed,
68 ordinary input tokens, 97,487 cache-creation input, 51,380 cache-read
input and 22,045 output. These categories sum to 170,980; they are not
uniformly priced. This does **not** establish any incremental subscription
charge or remaining quota. No extra inference on offline replay.

Two Opus writers cost an estimated $0.085000 and the reviewer $0.142088.
If the single passive reader difference ($0.0116782) held, those model costs
alone would require `ceil(0.227088 / 0.0116782) = 20` similar future visits.
Halve the saving and it takes 39; with zero saving there is no break-even.
At the observed pointer difference ($0.000956), it would take 238. None of
these estimates includes Steward labor, verification or maintenance. Timing,
cache behavior, model variance and the number of tool turns all confound a
one-pair comparison. **Positive economic return is unproven.**

## Version drift and reproduction

[Drift probe](drift.go.txt) compares `2c9a60d` and `9dbb6d9` directly after
`Start`, after reconciliation, before start and after retirement. The older
API takes `nil` where the newer takes an empty input. Before commitment the
older implementation returned the declared scope and the newer returned
empty. This internal transition need not be visible to a normal CLI user.
Reusing all old values (with or without an unchecked label) was wrong twice.
Invalidating everything required eight current observations, including six
unchanged values. This was a targeted offline counterexample, not a measured
model response to provenance or an estimate of real-world drift frequency.

Run `./lab morning` at the Manager root. Requires Node, a trusted Edda
checkout, Python 3, local Go and both historical Git objects. [Runner](../cases/morning.mjs)
checks the frozen inputs of all [20 records](records/), rebuilds the two
[decision](probe.go.txt) [sets](fresh.go.txt) and both drift snapshots,
replays excerpt selection and passive routing, and regrades saved answers.
No Claude client needed. A pass means measurement integrity, not a positive
hypothesis. Published notes are snapshotted for replay; changes to the living
pages don't rewrite this result. Records omit conversations and raw tool
payloads; this is regrading, not a full transcript audit.

**Next decision:** keep the passive pages and the optional signal path in the
lab. Do not automate wake-ups. Before scaling authorship, test whether a small
verified note plus links to the exact deciding functions can replace a full
source read on *unseen* maintenance work. Measure wrong decisions, not just
file counts, and include the verification cost.
