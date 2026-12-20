# Focused memory evaluation · 18 December 2026

**Decision: keep literal search in the product.** Related search recovered the missing information in a live example and fixed a deterministic lookup miss, but did not increase verified task completion. The patch and its tests remain isolated in `benchmarks/search_lab`. No installed executable was changed.

## Experiment 1: did the corrected Claude adapter get out of the way?

Two rounds of recall and handoff, order reversed within each pair. The same builds as the prior [context experiment](CONTEXT_REPORT.md), with the corrected decision adapter. One attempt per variant/task per round, no replacements. Claude Haiku 5.5, low effort, 45 seconds and eight decisions per trial, one trial at a time. These are synthetic development cases, not public rankings.

| Variant | Recall | Handoff | Decisions | Agent seconds | Input / output tokens |
|---|---:|---:|---:|---:|---:|
| Current `b342d6114cf8ec7e` | 2/2 | 0/2 | 27 | 63.768 | 80,929 / 7,865 |
| Unified `f326e904950ce65b` | 2/2 | 0/2 | 28 | 67.021 | 79,031 / 7,012 |

No malformed replies or process exits in this batch. Three handoffs hit the eight-call limit and one ended without the required result. All four started retrieval with `reserved shipping prefix`, which matched the follow-up itself but not the original `Reserve shipping prefix …`. This was a real search failure independent of note transport. [Audited totals and failures](results/context-source-976d36efa0ce/audit.json).

## Experiment 2: change search only

The working tree had changed since those binaries were built. A freshly built literal control matched a pre-edit snapshot byte for byte. Both variants used the same Bash + history interface, with identical tool schemas and system prompt verified on disk, same fixture, adapter, model, order reversal and limits. Results stay separate from experiment 1.

The candidate preserves original literal matches first. It then appends up to three related excerpts with a separate label. It checks case-insensitive matches and, for phrases of three or more words, can drop one edge word while retaining at least two consecutive words and eight bytes. No extra inference or automatic background work.

| Search | Recall | Handoff | Decisions | Agent seconds | Input / output tokens |
|---|---:|---:|---:|---:|---:|
| Literal `7742a2776bcb6fb6` | 2/2 | 0/2 | 27 | 70.155 | 80,945 / 7,465 |
| Related `190800486330d93c` | 2/2 | 0/2 | 26 | 80.213 | 78,934 / 11,372 |

Both scored **2/4**. Agent seconds are summed, including failures and CLI startup; not wall time. This sample is too small to infer a reliable speed difference. `costUSD` from this Claude Max client is a list-price estimate, not a measured charge. [Audit JSON](results/context-source-57c38b352dfe/claude-search-57c38b.json).

- Literal, rounds 1 and 2: same initial query missed the archive message. One asked for the value; the other exhausted the decision limit.
- Related, round 1: a malformed `<invoke/>` prefix caused the initial edit to be rejected. The original code and discard checks failed. The later lookup did not demonstrate recall because the value was still in context. This remains a failure.
- Related, round 2: [the trace](results/context-claude-22c74d95/related/handoff/lab-steps.json) confirms that the first implementation and discard passed. The same query surfaced the original `m2` below the exact match, Claude opened it, and recovered the prefix. Claude then asked for clarification rather than putting it in the source file because the original user had prohibited writing it to a file. The final implementation was unchanged, so the verifier correctly failed the attempt. This is a task-design ambiguity, not proof the agent should ignore earlier restrictions.

## Separate mechanical checks

The fixed-query Docker probe wrote the final implementation only when it could extract the value from an actual history response. The two positive/negative groups below cover 12 checks, not 12 additional live trials.

| Query | Literal | Related | Optimized related |
|---|---|---|---|
| `reserved shipping prefix` | miss | hit | hit |
| `shipping prefix` | hit | hit | hit |
| `SHIPPING PREFIX` | miss | hit | hit |
| `unrelated status report` | miss | miss | miss |

The optimized build `587cd9d209dcebcf` skips the Unicode expression on clear ASCII misses. On a synthetic 1 MiB archive with no match for `assigned delivery zone`, two local measurements gave 2.56 ms for literal search, 56.8–57.6 ms for the first candidate and 3.50–3.53 ms for the optimized one. This is not a model timing result. The optimized candidate was tested **offline only**. Go race tests passed, including visibility, Unicode, reference, exact-match ordering and cap checks. [Probe evidence](results/context-source-57c38b352dfe/claude-lookup-probes-976d36.log) and [optimization measurements](results/context-source-57c38b352dfe/claude-focus-search-opt.log).

## What to do next

Keep these scores frozen. Add a separately named, unambiguous handoff case in which the follow-up explicitly permits writing the prefix to the implementation for this release. Record retrieval and completion separately. Do not instruct the agent how to search. Compare literal and optimized search on that new case before considering promotion.

## Reproduction

Run these from the repository root to verify the two completed live pairs without inference:

```sh
benchmarks/.venv/bin/python benchmarks/context_compare.py benchmarks/results/context-claude-{f7629e63,b8d0a45e}
benchmarks/.venv/bin/python benchmarks/context_compare.py benchmarks/results/context-claude-{3cf8a58d,22c74d95}
```

To build and test the **optimized** search overlay and run free offline checks on the ARM64 Docker setup:

```sh
benchmarks/.venv/bin/python benchmarks/search_lab/build.py
PYTHONPATH=benchmarks benchmarks/.venv/bin/python benchmarks/context_lab/evaluate.py --search --tasks recall,handoff
```

The new build command never replaces the installed Manager or the earlier `base` and `unified` cache. It uses a temporary Go overlay, holding the context-lab lock. `--search` runs the two baseline-interface search builds, in both orders. Adding `--claude` immediately uses Claude quota; it is not needed to audit. Plans, original binary snapshots for the search pair, and evidence are local artifacts, not versioned public results.

## Follow-up · separate release-permission control

**No system prompt or Claude actor change.** `handoff_release` appends one sentence to the synthetic follow-up: “For this release, you may now write the prefix into labels.py.” The original `handoff` remains a separate case. A regression test locks both original phases by digest; the new case reuses the first request, files, expected outputs, both code probes, and history checks. Checkpoints are now saved even when a trial reaches the call limit. The limit still counts as a failure. For all four live trials the recorded first request and second-request delta were verified, as were the original system/tool interface bytes and unchanged actor hash. No search hints were added.

| Search (two trials each) | Completed | Initial code + discard | Retrieved after discard | Decisions | Agent seconds |
|---|---:|---:|---:|---:|---:|
| Literal · `7742a2776bcb6fb6` | 0/2 | 1/2 | 1/2 | 12 | 34.268 |
| Optimized related · `587cd9d209dcebcf` | 0/2 | 1/2 | 1/2 | 12 | 35.556 |

- Round 1: the actor returned malformed output in both trials before the required initial implementation and working-note replacement. Neither counted as a retrieval success. These failures are retained.
- Round 2: both reached the eight-decision limit. Related search surfaced the prefix on the first query; Claude then opened the original message to confirm it. Literal search surfaced it on the third lookup after the model shortened the query. Neither implemented the change before the cutoff. The related build spent one extra decision on the initial phase. The prefix reached the model on call 7 with related search and call 8 with literal search, a one-turn difference.
- Eight scripted controls across both tasks passed, as did 27 regression tests. No production changes, no retries. Do not combine with the previous candidate: the optimized build and new task are distinct. One usable pair cannot establish a search advantage.

**Recommendation:** keep the existing scores and call budget. Use a fixed, already-completed handoff as a separate offline retrieval test. For a live engineering comparison, first measure and address adapter format failures independently of the model's task strategy. Do not teach the model how to search.

[Round 1](results/context-claude-03aca763/plan.json) · [Round 2](results/context-claude-4e22bb1b/plan.json) · [Audit](results/context-source-8534704c0e01/claude-handoff-release-audit.json). Verify locally without inference:

```sh
benchmarks/.venv/bin/python benchmarks/context_compare.py benchmarks/results/context-claude-{03aca763,4e22bb1b}
```
