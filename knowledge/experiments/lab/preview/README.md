# Local Bash: preserve evidence without making the result longer

19 December 2026 · [Plan and amendment](plan.md) · [Measurements](measure.py) · [Go fixture](measure_test.go.txt)

**Changed in source:** [preview](../../../../internal/direct/shell_preview.go) and [regression](../../../../internal/direct/shell_logs_test.go). If the folded, excerpted text with omission markers is at least as large in bytes as the original, keep the original instead. This happens just above 16 KiB. No recovery slot, no path notice and no temporary copy for that result. A byte check is not a token counter. No change to execution semantics, permissions, model prompt or tools. The existing binary, invalid UTF-8 and >256 KiB paths stay unchanged. No installation.

## What the comparison showed

Compared current source to the [frozen preview](../../../../benchmarks/output_lab/compact.go.in), identical to the pre-change function except for a comment. All arms received identical inputs per run, three chunk sizes, real recovery writes with byte checks, and fixed-length placeholder paths for the token and size comparisons. Real Go JSON prefixes and a second UTF-8 series span 16 KiB + 0, 1, 16, 64, 128, 192, 256, 320, 512 and 1024 bytes. At +1/+16/+64 the strict rule avoided clipping in all six samples. At +16 it saved 151/153 rendered bytes (roughly 40 GLM tokens) while **showing more**; actual paths, timestamps and token counts vary. The other fourteen samples did not change. An initial 256-byte allowance for a potential path notice was too permissive: at +320 it added ~150 bytes. Not shipped.

| Test | Original | Strict (source) | Split middle (lab only) |
|---|---:|---:|---:|
| Unchanged saved smoke observation bodies | 311/311 | 311/311 | 311/311 |
| Files after eight 16,400-byte checks | 8 | 0 | 8 |
| Ninth, genuinely long check recoverable | No | Yes | No |
| Interior markers from [12 earlier logs](../../../../benchmarks/OUTPUT_REPORT.md) | 8/12 | 8/12 | 9/12 |
| Markers from six additional logs | 6/12 | 6/12 | 9/12 |

The archived bodies are **already delivered** excerpts, not unbounded outputs; none crossed 16 KiB. The stress cases deliberately hit a narrow edge, not measured production frequency. [Splitting](split.go.txt) the 4 KiB middle between distant diagnostic lines found the later real inbox test errors behind a decoy, but lost two earlier details. Do not silently substitute that policy. An initial fixture shared the previous log budget with the first stress case; an assertion caught it. The table uses the corrected, isolated rerun. No inference or performance claim.

## What other shells expose

- [Claude Code](https://code.claude.com/docs/en/tools-reference#bash-tool-behavior) documents foreground timeouts, file-backed output and background tasks. [Anthropic's API Bash tool](https://platform.claude.com/docs/en/agents-and-tools/tool-use/bash-tool) describes persistent sessions implemented by the host. These are different execution contracts. Don't silently make Manager's fresh shells stateful.
- [Codex](https://github.com/openai/codex/blob/main/codex-rs/core/src/tools/handlers/unified_exec.rs) separates a wait interval (`yield_time_ms`) from the command deadline (`timeout_ms`) and a token budget. [OpenAI's shell guide](https://developers.openai.com/api/docs/guides/tools-shell/) separates outcome from output. Returning control and killing a job are different actions.
- [Gemini CLI](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/shell.md) exposes background PIDs; [Pi](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/src/core/tools/bash.ts) exposes truncation, recovery paths, save errors and wall time. These are design references, not comparative scores.

## More consequential gap: who actually finished?

A literal text screen of 320 Bash requests across the [four smoke jobs](../diagnostics/README.md): 71 contained `sleep `, 41 `pgrep`, 23 `nohup`, and two `$!`. Counts overlap, may include quoted text and do not measure wasted time. No recorded command was executed. In an independent disconnected non-root Alpine container on the [prior image](../failure/trial.mjs), a Python driver forked a worker sleeping two seconds, printed `Sampling: 100%`, then either wrote `summary.csv` and exited 0, or exited 17 without the file. Bash captured `$!` and waited for the driver before checking. In **both** cases the driver was gone and `pgrep -f '[c]heck_sampling.py'` found one process. Only the exit result and file check distinguished them. Not an RStan rerun or memory test.

**Next experiment, not implemented:** when Manager owns a foreground child, test reporting its observed exit separately from unfinished I/O. For detached work, compare reliable completion receipts only for explicitly supervised jobs against ordinary Bash. Never infer completion from process names, report a child's exit for an unsupervised `nohup`, move timed-out jobs to the background, or extend a deadline. Score diagnosis, redundant relaunches, missing artifacts and waits. Keep the existing single Bash interface.

## Recheck

`go test -count=1 -run '^TestPreview' ./internal/direct` is self-contained with local dependencies. `benchmarks/.venv/bin/python -B knowledge/experiments/lab/preview/measure.py` also needs the existing local benchmark checkout, its pinned tokenizer and the four local archives. Uses temporary overlays and the real 128→256 inbox test mutation; no benchmark script from a trajectory, network fetch, or installed binary. No shared raw observations written.
