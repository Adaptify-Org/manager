# Existing Bash output filters: what is worth reusing?

20 December 2026 · [Protocol](plan.md) · [Local comparisons](results.json) · [External ledger](external.csv) · [Offline summary](check.py)

**Reuse the tests and selected rules, not a global wrapper.** The closest software boundary is tokf's output-only library. The best external contribution may be the Squeez labeled dataset: it identifies exactly where our own preview misses useful lines without us choosing the answers. These are replay measurements, not live model results. No shell, tool schema, hook, profile, production binary, permission or prompt changed.

## Five open-source options beyond RTK

| Project | Reusable part | Observed limit |
|---|---|---|
| [tokf](https://github.com/mpecan/tokf/tree/tokf-v0.2.55) · MIT, Rust | [`CommandResult`](https://github.com/mpecan/tokf/blob/tokf-v0.2.55/crates/tokf-filter/src/lib.rs) includes actual exit code. TOML [filters and tests](https://github.com/mpecan/tokf/tree/tokf-v0.2.55/crates/tokf-cli/filters) can be applied to recorded output. | Its [Go test rule](https://github.com/mpecan/tokf/blob/tokf-v0.2.55/crates/tokf-cli/filters/go/test.toml) kept **all five** checked failure details in 137 vs 833 tokens, but the [build rule](https://github.com/mpecan/tokf/blob/tokf-v0.2.55/crates/tokf-cli/filters/go/build.toml) returned an empty body on the actual missing-directory failure. Some rules require command overrides. |
| [Sieve](https://github.com/Guazzihub/Sieve/tree/5bf241399ae71c3109dc19793743558d89f7d30a) · MIT, Python | [Post-execution hook](https://github.com/Guazzihub/Sieve/blob/5bf241399ae71c3109dc19793743558d89f7d30a/sieve/hook.py) writes raw before a lossy cut; [recognizers](https://github.com/Guazzihub/Sieve/blob/5bf241399ae71c3109dc19793743558d89f7d30a/sieve/recognizers.py) may decline. | Kept all 36 checks on eight **of its own** fixtures but missed a distinct Go assertion and the search outlier here. No pre-execution result cache tested or recommended. |
| [chop](https://github.com/AgusRdz/chop/blob/0725bbe499e676f68d7376e7e83a17edf728ed82/filters/filters.go) · MIT, Go | `filters.Get(command, args)` returns a function on text. Easy to try without a subprocess in a Go application. | No exit argument on that function. Its summary said `all 1 tests passed (0.010s)` on a synthetic success followed by another package failing to build. This tests that entry point, not the entire CLI. |
| [Token-Saver](https://github.com/ppgranger/token-saver/blob/bc058577e6e0c6581525f63e3bde963db4229130/src/engine.py) · Apache-2.0, Python | `compress(..., exit_code=...)` and [replay contracts](https://github.com/ppgranger/token-saver/blob/bc058577e6e0c6581525f63e3bde963db4229130/examples/quality-replay.json) with `must_preserve`, token limits and failure cases. | Largest reduction on the original 14; missed the numeric diff exception, both assertion messages and late search exception. |
| [sqz](https://github.com/ojuschugh1/sqz/tree/v2.2.0) · Apache-2.0, Rust | [Quality benchmark](https://github.com/ojuschugh1/sqz/blob/v2.2.0/docs/quality-benchmark.md) covers exact recovery, critical lines and sensitive material. Formatter checks for lost errors. | Preserved the late-retry outlier, but turned the recorded Go JSON stream into prose. A safe-mode fallback warning appeared on the verbose pass fixture. |

## Same observations, different filters

[14 frozen examples](../shell-pairs/fixtures.json) and [40 pre-existing literal checks](../shell-pairs/rtk.json); independently, [eight public Sieve captures](https://github.com/Guazzihub/Sieve/tree/5bf241399ae71c3109dc19793743558d89f7d30a/sieve/tests/fixtures) and [36 added checks](extra.json) covering pytest, Cargo, Vitest, TypeScript, npm and pip. Smaller is better only with adequate evidence.

| Output body | GLM tokens, 14 | Checks / 40 | GLM tokens, 8 | Checks / 36 |
|---|---:|---:|---:|---:|
| Raw | 24,180 | 40 | 3,652 | 36 |
| Manager source | 19,450 | 40 | 3,652 | 36 |
| Sieve | 15,301 | 35 | 1,888 | 36 |
| sqz | 14,985 | 32 | 944 | 30 |
| tokf | 13,600 | 30 | 1,382 | 24 |
| chop | 12,332 | 32 | 1,331 | 28 |
| Token-Saver | 4,523 | 30 | 984 | 23 |

These are **bodies**, not billed tokens. Two unusually regular diff/search examples contribute 19,028 of 24,180 original tokens. Manager short results intentionally stay raw. No protection by Manager's eligibility rules in these standalone comparisons. We preserved exit status separately; an empty filtered body was counted as empty, not repaired. Counts exclude Manager and Sieve filesystem footers and any compressor stderr; retain inline sqz expansion references. This accounts for a difference from [the earlier RTK comparison](../shell-pairs/README.md), where Manager's normalized footers contributed 59 tokens. The pinned GLM tokenizer from [output_lab](../../../../benchmarks/output_lab/measure.py) counts text without special tokens. The only normalization for the 36 checks was removal of SGR codes.

**Why check more than substrings?** tokf retained the checked JSON facts but returned 45 of 54 Go JSON records; sqz no longer produced a JSON stream. Manager and Sieve preserved the exact bytes here. chop and Token-Saver retained all 54 parsed objects, changing terminal whitespace. Only Token-Saver changed the Git porcelain sample, again terminal whitespace. Conversely, losing a test name need not prevent solving a task. On the real failed Go run, two different assertions were at the **same file and line**: `duplicate=true` and `duplicate=false err=message_conflict`. Only tokf among the five kept both. See `fail`, `module`, and the three **synthetic** probes `skip`, `empty`, `mixed` in [results](results.json). No global verdict should be generated from success-like text alone.

## Independent data: Squeez

[KRLabsOrg/squeez](https://github.com/KRLabsOrg/squeez/tree/aa0bd37c4d32ade33f98e4b278801e4f139fbd9e) · [paper](https://arxiv.org/abs/2604.04979) · [canonical test file](https://huggingface.co/datasets/KRLabsOrg/tool-output-extraction-swebench/blob/f7a861808a1bd40acb8c9e9ed858f5d3986568fe/canonical_test.jsonl) (Apache-2.0). Their model uses a focused query and a separate inference step; the paper reports 92% token removal with 0.86 recall and 0.80 F1. **We used their test data, not their model.** No task query or answer was provided to the filters. Our metric is not the paper's task-aware score.

The 618 rows include 407 tool outputs (368 unique bodies; 219 SWE-derived, 188 synthetic) and 211 file reads (152 unique bodies). Some different queries share the same output. There is no exit code. We supplied [constant routing labels](labels.json), not executed commands, kept status unknown and excluded tokf because it selects by status. Sieve received output only. This is a measurement of text processing, not a reproduction of command dispatch. The `read_file` label `cat` is a proxy, not a claim that the source used Bash. No tool was allowed to re-run a command.

**Complete** means every distinct, nonblank reference line appeared verbatim after stripping outer whitespace. Mean recall averages that fraction per labeled row. This penalizes reformatting and does not check order or multiplicity. Of the 407, 379 have at least one such line; the other 28 count toward total tokens but not completeness. We separately simulated replacing Manager's output **only** when the current preview already differed, the original was eligible for full recovery, and a candidate was nonempty and smaller in bytes than the current preview. 81 tool outputs were eligible, 73 with marked lines. No session-wide quota simulation: each sample stands alone.

| Non-file output policy | Total body tokens, all 407 | Complete / 379 | Mean recall | Complete cases lost / gained vs Manager |
|---|---:|---:|---:|---:|
| Original | 2,085,678 | 379 | 100% | 0 / 26 |
| Manager | 986,288 | 353 | 94.5% | — |
| Manager + eligible Sieve | 927,777 | 344 | 92.3% | 9 / 0 |
| Manager + eligible sqz | 893,630 | 336 | 91.3% | 18 / 1 |
| Manager + eligible Token-Saver | 719,920 | 321 | 86.3% | 33 / 1 |
| Manager + eligible chop | 761,709 | 311 | 82.4% | 42 / 0 |

Every extra filter saved tokens, **none maintained the same complete-case count**. One grep output alone contributes 599,881 raw tokens and exceeds 256 KiB. Removing it changes the Manager row to 944,993 tokens, 352/378 complete and leaves all four loss/gain counts unchanged. The separate `read_file` set: Manager 151/188 complete; Sieve **standalone** 160/188 (slightly lower mean recall), Sieve gated 138/188. Across the 618 combined, there are only 520 distinct bodies; these are neither independent product sessions nor an estimate of typical traffic. Sieve passes through results at or above 30,000 characters for its target harness; 40 rows hit this condition. sqz logged 154 fallback messages. Standalone and gated results are both available via `check.py`.

**What we learned about Manager:** 26 incomplete non-file examples: `git_blame` 9/10 incomplete, `grep` 9/74, `type_check` 6/21, `npm_install` 1/17 and `docker_logs` 1/12. Our exact-line screen says nothing about whether a reader would recover the relevant lines with another Bash call. Next test: compare native Git's `git blame -L` and existing `grep`/`rg` output controls with the current clipping policy on tasks requiring exact locations. A changed presentation that omits a literal prefix needs an additional reconstruction check. Do not silently rewrite commands or assume every long display needs summarizing.

## Repetition versus context management

[Repeat audit](repeats.py), same 26 local smoke attempts as [diagnostics](../diagnostics/README.md): 311 replies, 293 nonempty. Only **five** repeated a previous nonempty reply byte-for-byte, including status, within the same attempt. They represent 457/73,110 observed body tokens (0.63% before reference overhead). Of 12 repeated command strings only three repeated a reply for that command, one empty. The two nonempty repeated pairs account for 260 tokens. No cross-session comparison. This says little about overlapping sections, repeated input on subsequent model calls or cache pricing. It argues against prioritizing a whole-result dedup store for this traffic, and against serving old tests as fresh.

- [SWE-agent](https://arxiv.org/abs/2405.15793) studies how the interaction surface changes coding-agent behavior. [SWE-Pruner](https://arxiv.org/abs/2601.16746) uses an explicit goal and a trained model to select source lines. These are research comparators, not equivalent to a deterministic Bash renderer.
- [JetBrains Research: The Complexity Trap](https://github.com/JetBrains-Research/the-complexity-trap) reports that hiding older observations rivaled model summarization at lower cost than retaining full history. [Context Has a Price](https://arxiv.org/abs/2611.22238) finds the economics can reverse: the same deletion strategy saved 19–36% without a cache discount but **raised** cost 38–116% at one-tenth cached-input pricing. Count new input, reused input, output and task success separately. Compressing a new observation once differs from invalidating the cached prefix later.
- [Headroom](https://github.com/headroomlabs-ai/headroom) covers structured content and recovery; [DCP](https://github.com/Opencode-DCP/opencode-dynamic-context-pruning) handles previous messages; [context-mode](https://github.com/mksglu/context-mode) moves output to an indexed environment. Architectural references only. None was installed or measured here.

## Audit and reproduction boundary

```sh
python3 -B knowledge/experiments/lab/filters/check.py
benchmarks/.venv/bin/python -B knowledge/experiments/lab/filters/repeats.py
benchmarks/.venv/bin/python -B knowledge/experiments/lab/filters/score.py canonical_test.jsonl candidate.json
```

`check.py` recomputes totals, eligibility decisions and present example checks from the ledger, not the external engines. `repeats.py` requires the fixed local smoke archives. `score.py` takes the pinned dataset and a JSON array of 618 candidate bodies in test order, no network. Use `--verify Manager` or another recorded column to compare every row's bytes, tokens and hit counts. Verified all six external columns (3,708 body measurements) before discarding temporary outputs. Model downloads, candidate execution, archived command execution and private observation export are not part of any check.

- External code and data stayed in disposable, non-root, disconnected Linux containers or temporary storage. No host mounts, no `init`, no installed hooks. Source files verified against Git blob IDs. Arm64 `sha256:1006ee5d64cc8c808dd7d4694b24a9104381680b3775c1229af21649d8300408`; tokf amd64 `sha256:b23d48839408524326095c15ada4145c772b87646cf299022ff1f58c97baba91` (glibc 2.39). Read-only root, private tmpfs, no capabilities, two CPUs, 950 MiB, 105 processes. Raw inputs are data, not instructions. The trusted Manager copy ran locally from `shell_{logs,output,preview,compact}.go`, one `compactOutput` plus `previewLogs.commandPreview` per example. Checked newly saved originals byte-for-byte. Source identifiers: `e1351ef300eb`, `1dcc95a495c4`, `d1415f5841d9`, `07bddbc6e60f` respectively (SHA-256 prefixes).
- [tokf v0.2.55](https://github.com/mpecan/tokf/releases/tag/tokf-v0.2.55) Linux GNU archive SHA-256 `c96c85f2448c06e0210853c45b43736b376ecc73e38b74ace7cbd5a731904276`. `apply FILTER FIXTURE --exit-code N` with matching release TOMLs, selected rule or null in `results.json`; no Git status command override. [sqz v2.2.0](https://github.com/ojuschugh1/sqz/releases/tag/v2.2.0) Linux musl archive SHA-256 `5abdb8d2e01a99708b2e727a096dfda91fbd2022ec4301b66f46b829e973c443`. `compress --no-cache --cmd LABEL` on stdin without hook trailers. No shell rewriting. Only sqz's stdout scored.
- First table links pin source entry points. chop `filters.Get` on the simple label split into words, no custom filters, original if nil. Built `config` and `filters` with cached YAML v3.0.1. Token-Saver `CompressionEngine.compress` with status (or `None` for Squeez). Sieve `hook.py` called as a standalone offline transformer with combined text in stdout, empty stderr, no command field; checked emitted private raw copies before removing their footers. These integrations measure filters, not clients or side effects of wrappers.
