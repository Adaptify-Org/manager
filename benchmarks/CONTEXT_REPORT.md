# Manager context comparison — 18 December 2026

**Keep the current production harness.** Baseline passed 11/14 and unified passed 8/14. Three pairs went only to baseline; none went only to unified. Five of unified’s six failed attempts encountered adapter issues. This comparison measures the systems end to end; it cannot establish that the unified context interface itself is inferior. No recurring observations were enabled.

## Design

Two matched rounds on Claude Haiku 5.5 (`claude-haiku-5-5`, low effort, restricted Claude Code CLI 2.1.328). Each task ran on both builds with the order reversed in round two. A single stateless decision actor supplied each reply; the actual Manager binary ran in a non-root, network-disabled ARM64 Docker sandbox. Eight decisions and 45 seconds per attempt; concurrency one. No model retries or substituted scores. This is a local synthetic experiment, not a leaderboard comparison or a comparison with GLM.

The baseline uses Bash, editable transcript/note files and `history`; the experimental overlay uses Bash plus `context`. The two builds also differ in tool descriptions and system text. No installed executable was changed. The original three-way pilot, which included recurring observations, is not pooled with these results. The initial adapter revision allowed JSON progress messages and rejected ambiguous commands. A second correction was applied **after** both measured rounds.

## Verified results

| Case | Baseline R1 / R2 | Unified R1 / R2 |
|---|---|---|
| Recall | pass / pass | pass / rejected arguments |
| Observe three stages | missed statuses / pass | malformed reply / pass |
| Revised requirements | pass / pass | pass / pass |
| Stop at first ready state | pass / pass | pass / advanced too far |
| Noisy diagnostic and correction | pass / pass | pass / pass |
| Multi-file repair | pass / pass | pass / malformed reply |
| **Original six** | **11/12** | **8/12** |
| New handoff challenge | missed lookup / missed lookup | rejected arguments / rejected arguments |
| **All cases** | **5/7 + 6/7 = 11/14** | **5/7 + 3/7 = 8/14** |

Eight matched pairs passed on both variants, three on baseline alone, three on neither. Two repetitions of seven inputs do not establish generalization. Neither variant used an archive or context tool outside the two tasks explicitly requesting memory work.

| All attempts, including failures | Baseline | Unified |
|---|---:|---:|
| Decisions | 80 | 68 |
| Summed agent seconds | 189.802 | 167.188 |
| Input tokens (including cache writes and reads) | 313,502 | 282,966 |
| Cache reads | 14,907 | 14,074 |
| Output tokens | 25,363 | 23,050 |
| CLI list-price equivalent, USD | 0.072534 | 0.065431 |

Actual Claude Max charges were not reported. The figures above are estimates at list price, not bills. Agent time includes CLI startup but not sandbox setup and final grading. The totals are misleading for speed because early failures save time. On the **eight pairs both solved**, baseline used **42 decisions and 104.711 s** versus unified’s **45 decisions and 120.202 s**. Unified was faster on three of eight; the median paired difference was +2.23 s for unified. These are descriptive numbers on a small subset, not a speed guarantee.

## Lessons from the traces

- **Archive search:** both baseline handoffs passed the initial code probe and removed the prefix from active context. The model searched for `reserved shipping prefix` and got the correction itself. The original said `Reserve shipping prefix`. Exact substring search missed it twice. Opening the correction did not help. A shorter `shipping prefix` matches the original in both saved transcripts. This shows a concrete retrieval failure, not loss of the archive.
- **Decision format:** Claude put progress inside `arguments` in 83 of 146 parsed decisions. Bash usually tolerated it. Manager correctly rejected extra fields on two note replacements and one archive reference. A complete `<invoke_tool>` wrapper and a partial `<parameter` marker caused separate format failures. Fixing the adapter cannot guarantee that the unfinished tasks would have passed.
- **Execution:** baseline read the three-stage worker too late in round one, and unified skipped the status check between advances three and four in round two. The fourth advance overwrote `READY`. This is a useful candidate for a future observation experiment, not evidence that recurring commands would have helped.

## Remediation and evidence

The post-run actor moves one unambiguous string `progress` out of tool arguments and accepts a single fully wrapped JSON tool object. It still refuses arbitrary surrounding prose, duplicate keys, partial tags, unknown tools, or a combined answer and command. The new parser preserved all 146 previously parsed decisions’ action payloads after moving progress, accepted the complete wrapper, and refused the incomplete marker. All three previously rejected context actions ran successfully in **scripted Docker replays** using the same unified binary. No live score was changed, and the post-run adapter has not been measured with Claude.

26 benchmark unit tests passed. Before the live experiment, 28/28 scripted paired controls passed. Separate clean-container handoff probes rejected stale casing, wrong prefixes and incorrect blank handling. For the next experiment, first check both variants on the handoff and recall cases using the corrected adapter. If the literal-search miss persists, test a small search change in isolation, preserving exact hits and references. No further live calls were made.

## Reproduction

- [Round one](results/context-claude-23177956/plan.json) and [round two](results/context-claude-ad609ccf/plan.json), pair `790d0405a8ad`. The plans contain task order, binary hashes (`b342d6114cf8ec7e` and `f326e904950ce65b`), source hashes and image digest. Each case has a verdict, request and decision logs, and tool results.
- [Audit JSON](results/context-source-790d0405a8ad/paired-claude-790d0405a8ad.json), [offline replays](results/context-source-790d0405a8ad/paired-claude-replay-7d83.log) and [grader controls](results/context-source-790d0405a8ad/paired-claude-handoff-controls.log). The local `results/context-source-790d0405a8ad/` directory also contains all seven source files hashed in the live plan; the working adapter is newer. Results and snapshots are local, not published.
- [Procedure and limits](context_lab/README.md). From the repository root, recompute the comparison without inference:

```sh
benchmarks/.venv/bin/python benchmarks/context_compare.py \
  benchmarks/results/context-claude-23177956 \
  benchmarks/results/context-claude-ad609ccf
```
