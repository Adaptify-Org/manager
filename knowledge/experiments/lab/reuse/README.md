# Reusing a Board observation across visits

18 December 2026 · [Protocol fixed before execution](plan.md) · [Probe](probe.go.txt) · [Lab case](../cases/reuse.mjs)

**A result describes what happened under particular conditions. It does not
establish that a current Actor holds a claim or can perform an action.**

Run `./lab reuse` from the Manager root. Requires Git history, local Go 1.26+
and Node. No dependencies downloaded. The trusted probe runs against temporary
builds of three fixed commits; it does not operate on a live Board or execute
checkout patches. Each policy starts empty and bears the initial probe costs.

| Reuse key | Producer executions | Correct reuses | Wrong answers / 24 |
|---|---:|---:|---:|
| Never reuse | 24 | 0 | 0 |
| Operation name | 4 | 8 | 12 |
| Commit + inputs | 16 | 8 | 0 |
| Probe sources + inputs | 12 | 12 | 0 |

The first two commits (`2c9a60d`, `a3ede12`) differ only in documentation.
The source key retained four measurements through that change. At `9dbb6d9`,
`need` and `reserve` became recognized inputs: with a live claim they gave
`need` and `reserved`, rather than the strict decoder's `unsupported`. Removing
the claim at that same revision changed all four results to `claim_required`.
The code is in [Board publication](../../../../internal/board/board.go),
[needs](../../../../internal/board/needs.go) and [reservations](../../../../internal/board/reservation.go);
these links open the current files, not necessarily the tested revisions.

Post-hoc control: replaying only the first observation per source, probe,
toolchain and request, **excluding claim status**, gave 8 wrong answers in 24.
The count was derived from the recorded sequence, not a fifth execution arm.

Two local runs (`9c079f7b`, `282d321c`) matched on full states and metrics;
a comment was corrected between them. Go 1.27.4, darwin/arm64. A separate
check verified that every reused answer traced to an earlier measured one.
Each run built three binaries, made 56 policy executions plus 24 fresh scoring
executions, and took 2.6–2.9 seconds. The scoring reference is the same Go
implementation executed afresh, not an independent specification of correctness.

This is a deterministic handoff simulation, not model collaboration. Each
measurement answers one narrow question about an isolated in-memory Board;
these keys are incomplete for real mutable workspaces. No model or dollar
savings were measured. Next: test whether a reader can identify which live
conditions matter when the earlier finding did not enumerate them.
