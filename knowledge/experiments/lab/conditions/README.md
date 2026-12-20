# When is the newest inbox submission misleading?

**For a keyed update, distinguish the latest submitted version from its
effective delivery state.** Before inferring readiness from a timestamp or
`mode`, consult the authorized current queue status. An unclaimed replacement
can keep the earlier deadline. If a prior in-flight version fails, the new
version can inherit its urgency. A ready batch is not evidence that a worker
started or acted. A manual read can include messages not ready automatically.

## Experiment 07 · 18 December 2026

`./lab conditions` runs the [offline case](../cases/conditions.mjs) using
only pinned Manager `9dbb6d9630aa6f8026ead16b586e625d03772260` and a temporary
Go module. Requires a local Go 1.26+ toolchain, Node and local Git objects.
No live registry, inbox, model, private message body or provider access.

I read the historical README and [inbox implementation](../../../../internal/inbox/inbox.go),
then froze the [protocol](plan.md) and [two rules](predict.mjs) before inspecting
the pinned [test assertions](../../../../internal/inbox/inbox_test.go) for this trial.
The links open current files; the runner uses the pinned revision. A temporary
[observer](observe.go.txt) wraps Notify and Inspect, recording successful
submissions, selector inputs and the observed ordered IDs and ready count.
It does not replace the original selection logic. All three original tests
passed; two exercised the selector. The reader receives inputs but not results.

| Input to the same selection rule | All inspections | Distinct inputs |
|---|---:|---:|
| Most recent submitted age and urgency | 10/12 | 8/10 |
| Queue's effective age and urgency | 12/12 | 10/10 |

- `TestBatch`, observation 3: the first version arrived at second 0, its
  replacement at 9. At second 10 both `two` and `urgent` were ready. The
  newest timestamp alone predicted only `urgent`.
- `TestFailedUpdate`, observation 12: after the original urgent delivery
  failed, replacement `three` was ready under a manual watch even though
  its own submission did not request immediate delivery.

Post-hoc, using effective age alone fixed only the first error; effective
urgency alone fixed only the second. There were no missing submission records.
Go 1.27.4 darwin/arm64; runs `92ba8d8e` and `d5d46418` matched on full recorded
states. Repetition checks reproducibility, not independent samples.

This is source-informed interpretation translated into deterministic checks.
I did not infer the effective state from a bare note: the observer supplied
it. The newest-only assumption is a constructed baseline, not a measured
mistake by another model. No evidence yet of token savings, autonomous
adoption, or a need to change Manager's delivery behavior.
