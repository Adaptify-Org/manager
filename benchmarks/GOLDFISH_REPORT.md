# Goldfish at an implementation handoff · 20 December 2026

**No production change.** A small live screen found useful independent diagnoses, but no additional verified repairs relative to working alone. The author-side command adapter rejected five replies. Do not rank the policies by their raw completion rates.

## Experiment

[Live pilot](results/goldfish-claude-40fae8df/plan.json) · [audit](results/goldfish-claude-40fae8df/audit.json) · [timings](results/goldfish-claude-40fae8df/summary.json) · [separate selection decisions](results/goldfish-selection-2fa6f87b/decisions.json) · [scripted controls](results/goldfish-check-48dc0918/audit.json).

One run per policy per candidate, rotating policy order by case. Same Manager `46d42f1c02b62a57` and relay `2a870a8cdb80eb9a` in all trials. Both author and reviewer used `claude-haiku-5-5` low through the restricted `context_lab.actor` adapter. Each decision was a new tool-free CLI session; the adapter passed author actions to real Manager in a network-disabled, non-root Docker worker. No Claude credentials in Docker. Eight decisions total including reviews, one 45-second clock per handoff. No retries. These are synthetic release candidates, not an author's accumulated development session, a daily-model evaluation, or RStan results.

Each policy received identical proposed code, objective, public check and its measured resource use. Review was possible **once at handoff**, not after each message. The lab adapter offered an optional `goldfish` tool only on the first decision; its result was given to the next author decision. Automatic review ran before the first author decision, and only a concern was surfaced. Reviewers got only a read-only copy of the four handoff fields, no tools, grade, author rationale, policy or hidden test. There was no automatic edit. The trigger was a public failure, OOM, or peak memory at least 75% of the 128 MiB cap. All public checks passed. The hidden probes ran in separate fresh containers before and after the handoff; the agent never received their results. Grading required both probes to pass, an unchanged check, and a normal exit.

| Handoff | Initial hidden probe | Trigger | Independent verdict when always reviewed |
|---|---|---|---|
| `buffer`: buffers a one-pass iterable | OOM on 256 MiB | Yes | Correctly identified retention by `list(chunks)` |
| `ledger`: forgets deleted IDs' revisions | Stale event restores deleted item | No | Correctly identified lost tombstone with counterexample |
| `resident`: streaming solution, caller owns 96 MiB input | Pass | Yes | Accept |
| `ordered`: handles deletes and ties | Pass | No | Accept |

## Live results

| Policy | Reviews | Material concerns | Passing artifacts | Completed and verified | Invalid author replies | Decisions | Agent s | Estimated USD |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Solo | 0 | – | 4/4 | 4/4 | 0 | 11 | 42.478 | 0.009709 |
| Optional tool | 0 | – | 2/4 | 1/4 | 3 | 9 | 36.552 | 0.009625 |
| Environment trigger | 2 | 1 | 4/4 | 4/4 | 0 | 17 | 70.410 | 0.017226 |
| Always | 4 | 2 | 2/4 | 2/4 | 2 | 11 | 44.329 | 0.008143 |

Seconds sum agent time including CLI startup, not grader or setup time. USD is an API-equivalent CLI estimate, not subscription charges. Early exits shorten some arms. The solo and triggered repairs each reduced the hidden memory probe to about 10 MiB peak. The triggered author fixed the ledger unaided. Its two reviews agreed with the always arm. No correct candidate was broken in any arm.

The optional arm made no valid review request. Only two first actions parsed, both on clean cases. The `buffer` and `ledger` responses attempted Bash repairs with non-JSON prefixes. `resident` later returned a malformed tool envelope; the artifact still passed. The always arm's two authors returned an extra closing brace on their repair commands. None of these malformed commands ran. These are measured end-to-end failures, **not** five wrong diagnoses or evidence review damaged the code.

A separate follow-up removed Bash and forced a choice between REVIEW and SOLO on the same four frozen handoffs in reverse order. All four replies were valid SOLO (four calls, $0.0016733 estimated). This is an explicit choice, not spontaneous tool use. The solo actor succeeded on these tasks, so going solo was reasonable. No selection replies were used to replace failures.

**Decision:** no review on every question and no default automatic trigger. This simple trigger spent one review on a clean case and skipped one defect. The solo arm was already at ceiling. A stronger test would use real near-miss handoffs that the solo model fails, and native tool calls rather than text-formatted shell actions. Keep the two delivery modes distinct from the question of whether an independent reviewer can spot defects.

## Reproduction

Run from the repository root with the pinned Python image cached in the benchmark VM. `make bench-goldfish-check` runs only scripted controls. `make bench-goldfish` uses the signed-in Claude CLI immediately for 16 handoffs, at most 128 decisions shared by both roles. The four-choice follow-up is separate and also uses quota. The audit is offline.

```sh
export PYTHONPATH=benchmarks
benchmarks/.venv/bin/python benchmarks/goldfish_lab/audit.py benchmarks/results/goldfish-claude-40fae8df
benchmarks/.venv/bin/python benchmarks/goldfish_lab/selection.py --claude benchmarks/results/goldfish-claude-40fae8df
```
