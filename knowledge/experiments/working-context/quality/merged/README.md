# Merged prompt: coding fixes and independent judgment

Installed Manager `e6ad79993d8aae78`, `gpt-6-luna`, 6 coding sessions and 2 advice sessions. See [the six actual patches](.), [measurements and responses](results.json), and [incident advice](judgment.json). The `M` label in the patch names means the installed Manager prompt, not the historical baseline. The executable hash is in `judgment.json` and the same base prompt hash appears in all eight sessions.

This used the [frozen fixtures and scoring](../README.md) with the [existing problem-solving prompt study](../short/README.md) as a historical comparison. No earlier model scores were rerun. The relay replaced no behavioral text: it preserved the installed prompt and normalized the whitespace before common progress guidance. Initial requests excluding the base instructions matched the two earlier control hashes on each task. Each generated patch was replayed on an untouched project in an offline grader. The logs showed `sh check` on all six, with `PUBLIC PASSED` returned to the model. Only `lib.rb` changed. No task was retried.

| Coding totals | Original Manager | Short principles | Merged |
|---|---:|---:|---:|
| Complete tasks | 6/6 | 5/6 | 6/6 |
| Hidden checks | 36/36 | 35/36 | 36/36 |
| Model requests | 34 | 35 | 34 |
| Shell calls | 30 | 30 | 29 |
| Cached input | 30,588 | 30,303 | 32,473 |
| Uncached input | 23,726 | 25,292 | 23,361 |
| Output | 10,748 | 10,653 | 11,208 |

The merged run passed both the scalar-to-hash deletion that failed with short principles and the two separate exploratory key checks, including the nil key that failed under the original prompt. The extra checks do not count toward the 36. These are one run per task and prompt, not evidence that the new instructions caused the improvement. No pricing conclusion follows from request counts.

**Advice:** same question (raise an upstream timeout from 200 to 500 ms?) in two disposable repositories. Both runs read the configuration and incident report and exported no changes. On queue saturation, the agent rejected the premise: all 200 failures occurred before any outbound request. For upstream timeouts, it supported increasing the timeout and proposed considering 700 ms to cover two 610 ms outliers. Its 200 ms remaining figure is gross, not net: local processing alone was 70 ms at p99, and queuing could reach 250 ms. A full 250 + 700 + 70 ms would exceed the 900 ms checkout deadline. This was not an observed latency; the incident's measured queue wait was under 6 ms. A better recommendation would reserve local processing time and cap the timeout by the remaining per-request budget.

Offline audit on macOS, from the `quality` directory: `python3 -B merged_check.py`. Live reproduction is optional and billable. With the tested binary on PATH, use `out=$(mktemp -d)`, `python3 -B short_prompt.py "$out" --live`, `python3 -B merged_check.py "$out" --live-advice`, then `python3 -B merged_check.py "$out"`. The reused collector's console label `short` means the current installed prompt; the audit prints `merged`.
