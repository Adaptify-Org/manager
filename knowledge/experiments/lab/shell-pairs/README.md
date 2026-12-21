# Bash experiments: compress the observation, preserve the evidence

19 December 2026 · [Protocol](plan.md) · [Reader design](live.md) · [Native follow-up](native-plan.md) · [Task text](tasks.json)

**Recommendation:** use tiny native renderers for well-identified formats, starting with verbose Go test output. Do not transparently prefix Bash with RTK. For long work, make completion independently inspectable. Both are lab prototypes. No runtime, hooks, installed CLI or live registrations changed.

## RTK versus Manager

Actual [RTK v1.4.0](https://github.com/rtk-ai/rtk/releases/tag/v1.4.0) musl ARM64 binary, archive digest checked against GitHub release metadata; no `init`. Disconnected non-root Alpine tmpfs, no host files mounted, 2 CPUs, 1200 MiB, 110 processes, image `sha256:1006ee5d64cc8c808dd7d4694b24a9104381680b3775c1229af21649d8300408`. Git 2.56.1, Go 1.26.12, rg 16.0.0. Manager Board/inbox/privatejson source subset, synthetic Git changes and event log, offline npm file dependency. Failure: disposable 128→256 receipt-window change. [14 measured commands, hashes, omitted facts and controls](rtk.json) · [plain fixture outputs](fixtures.json).

| Observation | GLM text tokens¹ | Literal facts present / 40 |
|---|---:|---:|
| Original | 24,180 | 40 |
| Current Manager preview | 19,509 | 40 |
| Explicit RTK wrapper | 5,055 | 32 |
| `rtk pipe -f …` after original | 13,591 | 36 |
| [Manager-native candidate](native.go.txt), post-hoc | 4,763 | 40 |

¹ Sum, not mean, dominated by two long regular samples. Pinned [GLM tokenizer](../../../../benchmarks/output_lab/measure.py), without templates. Counts exclude status; Manager includes normalized recovery paths. Original and pipe share the same bytes. Pipe has manually chosen filters, with unfiltered fallback on unsupported npm and an independent original exit status. Wrapper executes controlled commands separately and may see different durations/timestamps. All 14 native RTK top-level exit statuses matched. Literal checks include named passing tests; absence does not always hinder the task. This is **not** a general savings estimate.

- RTK did well on the verbose failure (833 → 129 tokens, all five checked details). But `rtk rg -n worker event.log | wc -l` gave **28**, plain **560**. Redirected plain `git diff --cached` passed reverse apply check; redirected RTK was not a patch (128). A JSON test stream remained parseable with the wrapper. Neither command rewriting nor adding `pipefail` is appropriate.
- Pipe-only is a real alternative but not a trusted verdict. The captured `go build ./missing-package` failed with `stat /tmp/project/missing-package: directory not found`. `rtk pipe -f go-build` on those bytes emitted **`Go build: Success`**. The explicit `rtk go build` correctly reported the error. The pipe test did not alter the original exit=1. Never overwrite actual errors with inferred success.
- [Headroom](https://github.com/chopratejas/headroom) also pairs compression with recovery. [DCP](https://github.com/Opencode-DCP/opencode-dynamic-context-pruning) mostly addresses prior context. Manager already has private session output recovery via Bash, so neither another model-facing retrieval tool nor a shell proxy is necessary for this experiment.

### Where custom rendering helps

[Prototype results](native.json): the prototype recognized just four samples. It retains test names, package names, unmatched lines and failure details while collapsing repeated Go RUN/PASS scaffolding. It shows a repeated literal substitution only for exactly matching row pairs and both sides of each exception. It describes only arithmetic sequences of numeric fields in numbered search rows. It explicitly labels the preview and offers an original file. For example:

```text
[paired rows: 499 only replace "east" with "west"; 1 other pairs below]
-item303,east,4
+item303,west,913
```

This is not a patch and must not enter a pipeline. The candidate runs **after** the command. No general shell parser, command execution or second model. Fourteen additional lab controls included numeric outliers, a second change of the same width, mixed commands, JSON, and missing recovery. They passed in the temporary comparison. The renderer assumes a supplied path is real; only the live native arms materialized it. In production, require successful bounded preservation before collapsing new content, respect retention limits, reject ambiguous or suspicious formats, and fall back to today's preview. Existing short outputs do not normally create files. No decision to expand retention. Fake diagnostics are possible and no format recognition authenticates output.

**New workload, unchanged renderer**: [15 local commands](transfer.json), five each of real Manager Git diffs, source `rg` and verbose Go package runs. No-match `rg` retained. 26,741 plain → 23,593 current → 21,156 candidate with current fallback, **10.3% below current**. It only applied to four verbose Go test outputs (6,926 → 4,489, 35.2% below current). No gains on the ten ordinary Git/search commands. Recovery path is simulated in this transfer check. This measures size only, not completeness. Don't generalize the 14-example result.

### Fresh readers and repairs

Opus 5.5 CLI 2.1.328. Same base and Bash-only MCP. The initial result was supplied with the task as untrusted text; subsequent Bash was unwrapped in every arm. One review of a large diff and one real Go repair per arm. The native follow-up came after seeing the other results. These are not end-to-end harness performance scores.

| Initial view | Correct | Bash calls | Input incl cache | Output | Summed CLI seconds | CLI estimate |
|---|---:|---:|---:|---:|---:|---:|
| Plain | 2/2 | 5 | 44,278 | 1,533 | 18.362 | $0.1541664 |
| Manager | 2/2 | 7 | 64,605 | 2,084 | 25.675 | $0.1891492 |
| RTK wrapper | 2/2 | 8 | 42,966 | 1,928 | 23.301 | $0.1257206 |
| Native follow-up | 2/2 | 6 | 34,087 | 1,803 | 23.346 | $0.1144720 |

All identified item303 and the budget change. The [native reader](diff-N.json) consulted the full diff, the [RTK reader](diff-T.json) investigated the omitted row, and [plain](diff-P.json) needed no extra call. All four repairs restored the tracked internal tree and passed an independent `go test -count=1 ./...`. Usage and time include extra checks and model variability, exclude fixture prep. No demonstrated correctness gain or repeatable cost advantage.

## Long-running work: a record beats a status-looking line in this sample

[15 Linux controls](jobs.json) · [worker and supervisor snippet](jobs.py.txt). Five modes each with ordinary Bash backgrounding A, Bash saving `$?` to `driver.exit` R, and explicit parent supervision S. Same driver emits `Sampling: 100%`, forks a sleeping worker and then succeeds, fails, fails after writing a CSV, kills itself, or exceeds 3s. A/R use BusyBox `timeout`, S owns and waits for the child and enforces a 3s deadline on its group. Cleanup differs; process-name counts are not driver identities. All started once, all allowed independent work, all had the expected artifacts. S surfaced the actual exit, signal or enforced deadline once in 5/5. R recorded 0,17,17,137,137: a numeric exit alone could not distinguish kill from timeout. A had no receipt. Successful follow-up shell status remained intact.

Six fresh sessions compared late failure and signal death; two additional sessions F got a **file** instead of the supervisor suffix. All eight produced the correct separate total and checked the CSV; no job restarted. Driver starts before model invocation, normally exits before first tool use. Not evidence of faster long work, or an official RStan rerun.

| Evidence | Exit 17 despite CSV | Signal 9 with no CSV |
|---|---|---|
| Ordinary Bash | [Unknown](late-A.json) | [Unknown](kill-A.json) |
| Bash `$?` receipt | [Identified 17](late-R.json) | [Observed 137, inferred likely SIGKILL](kill-R.json) |
| One-time supervisor suffix | [Saw 17, withheld confirmation](late-S.json) | [Saw 9, withheld confirmation](kill-S.json) |
| Supervisor JSON file, no notice | [Identified 17](late-F.json) | [Identified SIGKILL](kill-F.json) |

A file is re-readable, not inherently trustworthy. This file lived in a writable fixture; any production receipt needs scoped provenance, bounded lifetime and protection from substitution. Only claim facts for an explicitly owned child. Do not infer completion of arbitrary `nohup` jobs, extend deadlines, start unattended inference, or silently background a foreground command. The supervisor is a lab adapter, not deployed Manager behavior.

## Audit

`python3 -B knowledge/experiments/lab/shell-pairs/check.py` recompiles only the trusted Go renderer and checks fixtures, recorded metrics, 15 job records and 16 session summaries. No raw Actor command replay, external RTK, network, Docker or inference. CLI estimate for all 16: **$0.7950272**, not a bill. No retries. Records include answers and limited call metadata, not private workspace histories. This is an offline consistency check, not an independent rerun of Docker or the model sessions.
