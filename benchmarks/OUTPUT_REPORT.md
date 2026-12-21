# Shell preview lab · 18 December 2026

**Keep production unchanged pending broader evidence.** [Live recovery results](#live-recovery-test--19-december-2026). [Later live GLM results and file-recovery controls](#follow-up-completed-native-glm-preview-experiment) are below. The compact overlay reduced tool-result tokens in deliberately long logs, but also hid two plain facts that the standard preview showed. The same candidate is unlikely to change the 184 historical observations inspected. No prompt or tool-schema changes. No command rewriting, external RTK installation, or additional inference. The first GLM attempt stopped at private authentication before any trial. These are local development checks, not leaderboard scores.

## Long-output stress test

Twelve synthetic logs, three literal markers each: an opening identifier, one interior fact, and a final identifier. Scores refer to visibility in one response, not comprehension. Markers were checked outside the preview code. Compare the interior fact because every method retained the two endpoints. Two runs produced byte-identical [measurements](results/output-preview-1297775c/results.json). Counted output text only, using `tokenizers` 0.23.3 with the public GLM-5.3-Flash tokenizer at `46a050bec13002ad29ee795c16e61cf4fa3c4a9c`, no chat template or special tokens. The pinned JSON and checksums are in [the measurement script](output_lab/measure.py).

| Method | GLM text tokens summed | Interior facts visible | All markers |
|---|---:|---:|---:|
| Unbounded input (reference only) | 367,196 | 12/12 | 36/36 |
| Manager 64 KiB head/tail | 230,805 | 7/12 | 31/36 |
| Fold exact adjacent repeats then Manager | 218,110 | 7/12 | 31/36 |
| 5,000 first + 5,000 last tokens | 110,512 | 4/12 | 28/36 |
| 2,000 first + 2,000 last tokens | 44,505 | 1/12 | 25/36 |
| 6 KiB head + 4 KiB center + 6 KiB tail | 60,521 | 3/12 | 27/36 |
| Compact overlay below | 57,174 | 8/12 | 32/36 |

Token-edge arms slice at tokenizer character offsets; omission markers count toward totals. The local repeat-folding comparison is not an RTK measurement. The compact arm passes text up to 16 KiB through unchanged. It folds adjacent identical lines with explicit counts, then selects the middle excerpt around the first recognizable diagnostic in the interior or around the midpoint. It labels gaps in the resulting stream. Binary data, invalid UTF-8 and outputs above 256 KiB use Manager's original bounded preview. It buffers more bytes than production and saves no full log. UTF-8, chunking, repeat counts, long output draining and exits are tested. The diagnostic vocabulary is English-biased and selection can be distracted by an earlier warning. The synthetic set favors certain diagnostic forms. Compact gained `error-middle`, `trace`, `plain-middle`, but lost `plain-early` and `plain-late`; both approaches missed `multilingual` and `decoy`. No universal improvement follows.

## Paired Docker check

Two independent cases, chosen to exhibit *opposing* tradeoffs. The offline provider first reads the file and makes a selective second read if the marker is missing. Both arms passed 4/4 in two reversed rounds, using 14 scripted requests each. For the compiler failure compact needed three requests to standard's four. For the release artifact the pattern reversed. Across the four attempts per build, tokenizing each returned tool observation once gave **102,474 standard vs 25,322 compact** (75.3% lower). These are not total model input, paid usage, or speed measurements. The two builds differ only in the experimental output capture. Recorded system prompt and tool schemas matched across all trials and the previous native GLM fixture. [Round 1](results/context-glm-check-adc0eca5/plan.json) · [Round 2 and audit](results/context-glm-check-6094d368/comparison.json).

All 184 previously saved GLM tool observations from 19 smoke, focused RStan, and fast trials were below both 16 KiB and 10,000 GLM tokens. The largest was 3,940 tokens; four already contained a truncation marker. Those are saved excerpts, **not** original unbounded streams. They cannot establish how often a new preview would matter in everyday work.

## Reproduction

```sh
make bench-output-measure  # local tokenizer; fetches only pinned tokenizer JSON if absent
make bench-output-check    # offline ARM64 Docker + real experimental binaries
make bench-output          # live GLM in Manager's embedded terminal, billed after confirmation
```

Live: two tasks × two builds × two reversed rounds. At most 64 native GLM requests, 45 seconds per attempt, 2,048 output tokens per request. No dollar cap. No token sent to Docker. The agent chooses its commands; it can avoid large output entirely. Retain all attempts. Inspect actual tool choices before interpreting any difference. Keep GLM as a screen, not a substitute for validating a daily Opus 5.5-tier harness.

Separate shared case `./lab recall` measures which facts a lookup exposes, not command output or model performance. On eight answerable and four negative synthetic queries, related search raised top-three current answers from two to five but introduced two false hits and did not eliminate stale-first results. This is another reason to measure lost information as well as tokens saved.

## Follow-up: completed native GLM preview experiment

The initial attempt above stopped at authentication. A later **live** paired run was completed and audited: `context-glm-345d4ed1` and `context-glm-d425d357`, pair `51b7740e4f0e`. Both rounds used the same system prompt, tool schemas, model, effort, deadlines and two tasks, with order reversed. [Audit and frozen benchmark sources](results/context-source-51b7740e4f0e/audit.json).

| GLM-5.3-Flash, low | Verified | Calls | Input tokens | Cached | Output | Summed agent seconds | Reported USD |
|---|---:|---:|---:|---:|---:|---:|---:|
| Standard | 4/4 | 14 | 146,210 | 84,224 | 840 | 14.781 | 0.01224462 |
| Compact | 4/4 | 14 | 55,877 | 32,256 | 672 | 11.400 | 0.00484683 |

Observed 61.8% fewer input tokens, 60.4% less reported cost and 22.9% lower summed agent time. These are small-sample observations, not general estimates. In every compiler trial GLM started with targeted grep and avoided a long result. In every release trial it read the whole file, and both compact attempts then searched again. The release task accounts for nearly all token savings. These trials did **not** test temporary files.

## Follow-up: can a missing line be retrieved without rerunning a job?

**First, scripted Docker controls.** A new synthetic worker prints a fresh random 24-hex receipt among 3,100 progress lines. Its file records a SHA-256 digest rather than a copy of the receipt. The grader checks the answer against the digest, unchanged worker and a single start marker. This tests observable artifacts, not adversarial tamper resistance. The same scripted reader ran the worker without redirecting stdout. With a file notice it used ordinary Bash to read the receipt. Neither initial preview contained the receipt. No new tool or model-facing guidance was added.

| Build | Verified receipts | Worker starts | First observation | Targeted read |
|---|---:|---:|---:|---:|
| Compact `3ae39e649e3806f9` | 0/2 | 1 per trial | 4,180 tokens | unavailable |
| Compact + file `42a924a91b54dddd` | 2/2 | 1 per trial | 4,225–4,226 tokens | 24–27 tokens |

[Reversed-order controls](results/context-glm-check-eba103aa/comparison.json). The control failures are deliberate and retained. The receipt is random; a scripted pass requires real recovery. Counts are text tokens, not total charged tokens. An autonomous model could use redirection, tee or grep from the start in either environment. The test demonstrates recoverability, **not** that agents need or will use it.

Benchmark-only overlay: when the compact preview omits text, retain up to eight unchanged text logs (at most 256 KiB each, 2 MiB total) in a 0700 temporary directory with 0600 files. The directory is removed at normal session close. Binary, short and oversized outputs are not saved. This is not a security boundary from the same user. A crash may prevent ordinary cleanup; Docker trials also remove the sandbox. Never deploy automatic storage of potentially sensitive command output based solely on a synthetic test. Race tests verify complete recovery, private permissions, fallback on storage error, limits, cleanup, exit status, and a single execution.

The first `make bench-recovery` live attempt stopped at private authentication before inference. The subsequent completed live run is reported below. Compare independently:

```sh
make bench-recovery-check   # offline; expects two missing-file controls and two recovered answers
make bench-recovery         # live GLM in Manager terminal; max 4 trials / 32 requests, no dollar cap
benchmarks/.venv/bin/python benchmarks/context_compare.py benchmarks/results/context-glm-{345d4ed1,d425d357}
```


## Live recovery test · 19 December 2026

**GLM used the supplied file in both attempts, with no new tool, system instruction, or user hint.** This is a separate experiment from standard vs compact above. [Round one](results/context-glm-b098241e/plan.json), [round two](results/context-glm-7dc178d8/plan.json), [audit and frozen source inputs](results/context-source-fc5b5c6b205d/audit.json). Pair `fc5b5c6b205d`, GLM-5.3-Flash via Baseten, low effort. Reversed trial order, no replaced attempts, 45 seconds and eight requests per attempt. Source hashes matched disk and the audit reproduced the saved comparison byte for byte.

| Compact preview | Receipt surfaced | Verified answer | Requests | Summed agent seconds | Input | Cached | Output | Reported USD |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Without file | 1/2 | 0/2 | 12 | 15.794 | 67,983 | 46,848 | 1,669 | 0.00541019 |
| With file | 2/2 | 2/2 | 10 | 8.516 | 49,848 | 37,632 | 798 | 0.00336036 |

Only one task repeated twice per build. All four initial observations omitted the random receipt. Both saved-file trajectories show GLM reading the actual path advertised by Manager, extracting the receipt, and writing just its value. Both passed the single-start, worker-integrity, and digest checks. Without the feature GLM created its own log using `tee` once, located the receipt, but copied the entire labeled line instead of just the value. In the other attempt it searched unsuccessfully and exhausted the eight-call budget. The latter was not graded for worker preservation after the limit. Count both attempts as failures, but only one as a retrieval miss.

Combined provider cost: $0.00877055. The compact + file pair used 26.7% fewer input tokens and 37.9% less reported cost, with 46.1% lower summed agent time. These differences are descriptive, not estimates of typical savings. One failure was a formatting error. The stronger finding is that an agent could discover and use the path on its own. No Opus-tier result is implied. Next: test on ordinary coding workloads where most output should remain untouched, and require a retention/privacy decision before enabling persistent or automatic capture outside the disposable benchmark.

```sh
benchmarks/.venv/bin/python benchmarks/context_compare.py benchmarks/results/context-glm-{b098241e,7dc178d8}
```

## Everyday coding controls · 19 December 2026

The broader trial compares **compact** with **compact + recovery**, using the same two binary hashes as the live receipt test. The model-facing prompt and tools match across the two builds. First-round order alternates by task and reverses in round two. Coverage: integer arithmetic, multi-file aggregation, shell argument forwarding, changing normalization requirements, noisy diagnostics with a correction, and CSV parsing. Code outputs receive independent clean-container probes. A new CSV case includes a 2,600-row check, which cannot be edited to get a pass. Checks include quoted commas, escaped quotes, multiline fields, signed values and empty input.

**Scripted Docker results, not a live GLM score:** [Round 1](results/context-glm-check-7c09efbb/plan.json) · [Round 2 and comparison](results/context-glm-check-6ca4e9e9/comparison.json).

| Build | Verified | Scripted requests | Summed agent seconds | File notices |
|---|---:|---:|---:|---:|
| Compact | 12/12 | 38 | 2.080 | 0 |
| Compact + recovery | 12/12 | 38 | 2.110 | 4 |

All 16 shell results per build across the five short tasks were byte-identical between variants, including the noisy check. In the verbose CSV case the actual check exited 1 before the fix and 0 after it, in all four trials. Recovery added notices only to the four long check outputs on the saved build. This demonstrates selective capture and parity on scripted paths, not autonomous tool use or a model speedup.

**Historical replay:** the two Go preview functions passed 184 previously delivered tool-result strings from 19 GLM trajectories unchanged, creating no output directory. Longest saved observation: 14,174 bytes. No saved commands were executed. Four strings already contained truncation markers, so the replay cannot say what would have happened with the original unbounded streams.

The new live run stopped before inference because the runner required a private interactive terminal. No trial was started by that attempt. The paired batch runs 24 trials, up to 192 paid requests, 45 seconds per attempt, no local dollar cap. No installation or production change.

```sh
make bench-coding-check    # free scripted paired Docker controls
benchmarks/.venv/bin/python benchmarks/output_lab/replay.py  # needs the recorded local jobs
make bench-coding          # paid native GLM; starts without billing confirmation in Manager terminal
```
