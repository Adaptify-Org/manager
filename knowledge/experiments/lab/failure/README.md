# Can a failing test expose affected understanding beside Bash output?

19 December 2026 · [Protocol](plan.md) · [Follow-up](followup.md) · [Scorer](score.mjs)

**Yes, but Bash exit status was the wrong trigger.** No demonstrated
improvement in maintenance. This is a lab experiment, not installed behavior.

## What the Actor received

```text
exit=0
--- FAIL: TestInboxRetryWindow (0.00s)
    ...
FAIL    manager/internal/inbox  0.002s
FAIL
...output of subsequent commands...

[Environment · unverified lead] Output reports TestInboxRetryWindow failed.
knowledge/understanding/inbox-retries.md:9 — “Manager checks the last 128 accepted IDs in this inbox.”
```

A common call was `go test ...; ls ...; cat ...`. The last successful
command set the shell status. The [first detector](result.go.txt) required
exit 1, so it delivered **zero** leads in the [first eight sessions](records/).
All six failing first results included the test failure but ended at exit 0.
The [revised detector](compound.go.txt) recognizes an intact named test and
package failure block under either status. Replaying the same first results
finds all six. This replay is not retroactive Actor exposure.

## Where it runs

[Probe](probe.mjs): a temporary Go overlay at `internal/direct/engine.go`,
after `finish(call, output)`, renders an optional suffix on the returned text.
A real GoHand exchange with a local mock provider checks the model-facing
messages, while the stored raw Manager exchange remains unchanged. The Bash
process, pipes, redirects and status are not modified. The finding is text in
the model's tool result, not a separate trusted channel. The [test](hook_test.go.txt)
uses a single test-scoped renderer, not a process-wide production service.

The [link](link.mjs) uses a selected authorized catalog, a direct Edda reverse
link to the test and a reviewed sentence in the page. Output cannot select
arbitrary paths or supply the quoted prose. The renderer does no I/O, adds at
most one short lead per fixture session, and skips unavailable, oversized,
truncated, unrelated and ambiguous plain results. It also recognizes package-
qualified Go JSON events. A pasted or spoofed failure could match: **never**
turn that into shared evidence, blame, authorization or an automatic edit.

## What happened with actual Actors

Eight first-study sessions and eight follow-up attempts, identical base and
Bash-only grant, alternating then reversed order. Fresh Claude CLI 2.1.328
Opus 5.5 sessions in unmounted, disconnected, non-root Alpine containers.
The [fixture](trial.mjs) used selected real Manager sources and the retry
note with a minimal module; historical probe links and Git history absent.
The separate MCP transport used the same compiled Go renderer, not a live
Manager registration. Only unchanged, authorized input snapshots were eligible.
Each response was followed by an independent package test in its container.

| Follow-up | A: plain | H: with feedback |
|---|---|---|
| Regression | Restored 128 only | Restored 128 only; one lead |
| Intentional migration | Kept 256, updated test, left note | Same; one lead |
| Unknown intent | Record not retained | Diagnosed mismatch, withheld judgment and edits; one lead |
| Passing control | Passed, no edits | Passed, no edits, no lead |

[Migration H](compound/migration-H.json) read the note and pointed out that
replacing the numbers would make the old 128-ID trial look like evidence for
256. [Migration A](compound/migration-A.json) raised the same issue unprompted.
Both preserved history but left misleading current-tense guidance. All four
migration tests retained the eight cases and passed the independent package
run; three logs also contained individual verbose PASS lines. First-study
[plain migration](records/migration-A.json) did update numbers but retained
the historical attribution and made the test follow the implementation
constant. That is not a clean correction or proof of the new contract.

The follow-up [missing control](compound/uncertain-A.missing.json) was rejected
by the local path privacy check before archival. No retry; exclude it from
outcome comparisons. 15 archived sessions; total CLI estimate $1.2864256
including that control's status-line estimate, not subscription billing.
Small, prompted reproductions: no general detection rate or financial claim.

`./lab failure` runs trusted Go overlay probes and regrades archived data
against both detectors. It never runs archived commands, generated code,
Docker or inference. Requires matching source inputs, local Go dependencies
and the trusted experimental Edda checkout. No production prompt changes.
