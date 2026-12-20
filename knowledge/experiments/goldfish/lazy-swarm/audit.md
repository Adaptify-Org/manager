# Manager environment audit · 19 December 2026

Follow-up to the [design review](README.md). Local `feature/agentfile` at `9dbb6d9` **plus ongoing edits**, not an installed release. Read-only with respect to the product. This targeted sample cannot estimate the prevalence or business cost of mistakes or attribute them to individual Actors.

## When Manager knows something the Actor cannot see

The [audited RStan investigation](../../../../benchmarks/RSTAN_REPORT.md) changes the recommendation about **runtime diagnostics**, not generic related-page suggestions. The 900-second foreground deadlines were visible; the observed memory kills were not. A later background launch showing 100% was not proof of completed outputs. All three RStan attempts missed all four estimate files. There is no paired result for RStan with notices.

I checked both saved audit summaries and the [counter reader](../../../../benchmarks/memory_lab/events.go.in), not a new job. In the scripted treatment 8/8 group kills surfaced; 16/16 no-event commands stayed quiet. On the separate live GLM batch task the two plain runs each incurred a second kill, neither treatment run did. Both builds passed 2/2. This is measured avoidance of one diagnostic rerun in each of two cases, not improved correctness or proof of a general speedup.

- Preserve the original status and shell streams. An isolated, authorized execution group recording an `oom_kill` increase supports **a kill in that group during the interval**, not a particular victim, allocation, or cause of a timeout. Even successful shell status can coexist with that fact. Suppress the notice if scope or counters cannot be established. A root-like cgroup path alone does not establish exclusive use. Never infer OOM from exit 137.
- [Local command runner](../../../../internal/direct/local.go#L116): when `exec.ErrWaitDelay` occurs, the bare `[output truncated]` label conflates an I/O wait with a [preview cap](../../../../internal/direct/shell_preview.go). More accurate: `[Manager: shell exited; I/O still open after 1s. Output may be incomplete.]` Do not assert which process held a pipe. This is independent of the memory signal.
- Return-time information cannot recover 900 seconds already spent waiting. Compare the existing overlay under matched RStan limits before expanding it. Measure the next action, repeated kills, estimates produced and verifier result; keep timeout and verifier outcomes separate. No intervention, inference or deployment in this audit.

## A contract ambiguity present from the start

[S1.7.2](../../../spec/sections/R3/F1.7-application-tasks.md#L14) says a repeated ID counts once and the same key replaces the pending version. Both clauses omit important scope. This wording, the 128-receipt bound, and same-**topic** replacement already coexist in `9a4f8f0` (then `spec/sections/R3/…`). Not later drift. [README](../../../../README.md#actor-inbox) gives both limits but not the following interaction.

**A pending keyed update can reject its own original request.** Verified via a temporary Go test overlay using the [existing stdio API sandbox](../../../../tests/inbox_test.go), temporary Manager build/home, no provider and zero Processes. Send an urgent keyed message, then a different ID in `later` mode with the same topic and key. The replacement inherits `now`. Keep it pending. Send and acknowledge distinct unrelated IDs one by one. Repeat the replacement exactly, then retry with only its mode changed. Retries did not advance the receipt window.

| Later accepted IDs | Original `later` | Changed to `now` | Pending control, same key but other topic |
|---|---|---|---|
| 127 | duplicate | `message_conflict` | duplicate |
| 128 | `message_conflict` | duplicate | duplicate |

Two pending messages, one urgent, before and after the probes. No duplicate delivery observed. In a separate direct queue probe, mode inheritance after a failed in-flight delivery gave the same original-retry switch. An acknowledged unkeyed ID can instead be accepted as new after eviction; [the existing test](../../../../internal/inbox/retry_window_test.go) checks the exact boundary.

Why: [Notify](../../../../internal/inbox/inbox.go#L106) compares the original normalized submission hash while its receipt survives, then compares the pending **effective** message. [Reconcile](../../../../internal/inbox/inbox.go#L233) can also alter effective mode. The [retry page](../../../understanding/inbox-retries.md) correctly excludes keyed updates; the [delivery page](../../../understanding/inbox.md) explains urgency. The gap is their **interaction**, not either historical report. Decide whether pending retry identity should survive urgency inheritance before changing semantics or writing an expected-behavior test. Qualify the bounded guarantee and topic in the specification independently.

## Actual drift and current work in progress

- **Stale shortcut advice:** the local handover’s “What to try” still recommends F1/F2. They worked at `9dbb6d9`. The [current UI](../../../../internal/cli/center_app.go#L275) ignores Manager function keys; [both shortcut tests](../../../../internal/cli/center_app_test.go#L153) pass. [F2.7](../../../spec/sections/R3/F2.7-host-status.md#L52) still promises F2. Use Tab or the view selector; Select or `/select`, then Esc. Correct present-tense advice, not the old release entries.
- **Board scope needs qualification:** a live claim still authorizes a finding, but a held descendant goal gives it the [goal scope](../../../../internal/board/goals.go#L174), not necessarily the claim's exact label. [TestGoalContinuity](../../../../internal/board/goals_test.go) covers `.` → `api/retry`. The [Board guide](../../../../README.md#workspace-board) mentions attachment but the finding/trail rows alone can mislead readers about routing. Goal support is in progress, not a released regression.

## Which verification would actually notice?

`./lab verify` passed 8/8 (seven named tests). The full Board and inbox package tests passed on the working tree. Each row below is one isolated Go overlay, with unchanged tests, running both complete **package** suites, not all of Manager or a real product change.

| Changed limit | Outcome |
|---|---|
| Replay changes 128 → 96 | Green: [replay test](../../../../internal/board/board_test.go#L38) follows `maxChanges`. |
| Answers 5 → 6 | Green: [bounds test](../../../../internal/board/needs_test.go#L103) follows `maxAnswers`. |
| Notes 32 → 24 | [TestFocusedBoardResponse](../../../../internal/board/focus_test.go#L125) failed outside the seven selected tests. |
| Receipts 128 → 256 | `TestInboxRetryWindow` failed at both acknowledged 128 cases. |

The first two still test useful behavior (overflow refresh and the reserved final slot). They do not independently protect the published numbers. Pin a number independently only if it is a contract. The [replay](../../../understanding/board-replay.md) and [needs](../../../understanding/board-needs.md) explanations add recovery and authority distinctions beyond those numbers. No contradictory claim found in the four pages within the checked scope. The [needs](../../../decisions/needs.md) and [handoff](../../../decisions/handoff.md) decisions still distinguish answers from permission and past success from current grants; handoff reviewed by source/test inspection only. `TestBoardRecovery`, `TestBoardUserNeeds`, `TestBoardGoalHandoff` and `TestInboxAPI` also passed.

## Availability is not accuracy

Snapshot before this report: README, knowledge index, and Markdown under docs, knowledge/{decisions,understanding,spec}. Simple relative inline link scan outside fenced blocks, ignoring fragments for file existence. 262 references in 105 working-tree documents and 204 in 99 corresponding HEAD documents: no missing local targets in either snapshot. **33 links from the edited index reached 31 distinct untracked files**, including all four pages. The new retry test is also untracked. This is a portability warning, not a broken HEAD or a reason to publish private material. No blanket staging. No general Markdown validation claim.

Selected working source SHA-256 prefixes: inbox.go `c36614857e160`, board.go `9a5b03d9e5610`, needs.go `9cc223c81ca6e`, center_app.go `a120a89cc5896`, F1.7 `04cd1f6f7af0f`. No private runtime histories used.
