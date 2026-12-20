# What did the Bash error actually tell the Actor?

19 December 2026 · offline archive audit, isolated Manager overlays and eight fresh reader judgments. **No runtime deployment.** The most useful distinctions were available to the execution host, not recoverable by matching words in the output.

**Integration follow-up:** local Bash diagnostics are now in [Manager source](../../../../internal/direct/shell_observation.go). The [regression tests](../../../../internal/direct/shell_observation_test.go) check the original recorded result alongside the model-facing notice. The I/O notice explicitly says the holder is unknown. The reader scores below concern the earlier wording. The probe now runs the integrated tests on this checkout rather than applying the historical overlay twice. No installed binary change.

## Existing observations

[Local aggregate audit](audit.py): four completed GLM smoke runs with returned Bash observations in the sample. The fixed IDs below avoid including later or ongoing jobs. Manager versions, tasks and ceilings vary. One `source_call_id` per result, matched within the same step. No replay of any recorded command. No raw trajectory published here.

| Job prefix, excluding `-smoke` | Digest¹ | Calls | Returned | Deadlines | Over limit | `timeout` only at deadline |
|---|---|---:|---:|---:|---:|---:|
| 20261218-103804-775415 | 673d02f1186250af | 40 | 37 | 4 | 3 | 0 |
| 20261218-113041-932316 | 04898c04ea4d69e1 | 121 | 120 | 12 | 5 | 2 |
| 20261218-140406-944707 | 2fce45fbb81f0e5d | 49 | 47 | 1 | 0 | 0 |
| 20261219-161733-514400 | 21e6a5668bd7a61f | 110 | 107 | 2 | 0 | 2 |

¹ First 16 hex of SHA-256 over concatenated trajectory SHA-256 bytes in path order.

- 26 attempts, 320 calls, 311 observations; nine calls without a returned result are **not** counted as errors. 241 zero, 51 other exit codes, 19 timeouts. Six timeouts immediately followed another timeout among returned results within a trajectory; that does not prove a redundant retry.
- 13/19 timeouts had no command output. Eight `timeout_s` requests exceeded the observed 120s ceiling. Four calls used `timeout` instead, two for exactly the 900s ceiling actually applied. These two are not lost time. Three timed out under requested durations, four at the default without a request. [GoHand](../../../../third_party/gohand/internal/loop/host.go#L232) reads `timeout_s`, not `timeout`. **70** returned calls had only the unrecognized spelling; a warning on every one would be noisy. Historical argument/status matches are not proof that the actor misunderstood a limit or that a task needed more time.
- Two empty `exit=-1` responses and eight bare trailing `[output truncated]` labels. Historical text alone does not identify a signal, pipe holder or an OOM. See [RStan](../../../../benchmarks/RSTAN_REPORT.md) for independently observed memory events, not replicated here.
- 35/241 zero and 29/51 other exit results matched a narrow screen for a leading `fatal:`, Python traceback or Bash missing-command/path line. These lines were **already visible**. They can be printed data, deliberate probes, or earlier diagnostics; no classification as confirmed failures. Do not equate stderr with failure or add diagnoses based on string matches.

## What the prototypes changed

[Probe](probe.py) temporarily overlays [local execution](../../../../internal/direct/local.go), [return boundary](../../../../internal/direct/engine.go), [GoHand argument handling](../../../../third_party/gohand/internal/loop/host.go), and [Claude bridge](../../../../internal/direct/claude_tools.go). [Renderer](diagnostics.go.txt) and [fixture](diagnostics_test.go.txt) are test inputs, not production Go files. Fail closed if a source splice has moved. The experimental runner uses a per-invocation fact record, never another inference call. Shell semantics, permissions and deadlines remain unchanged.

| Existing response | Extra information in the facts arm |
|---|---|
| `exit=-1` | Actual signal number/name for the supervised shell from `WaitStatus`. No OOM inference, no claim about a child. |
| Bare `[output truncated]` on `ErrWaitDelay` | Replace **only that model-facing suffix** with the shell's exit and unfinished I/O after 1s. Leave preview omissions untouched. |
| `timeout=2s` | Only if relevant: `timeout_s=600 exceeds the 2s host limit` or `unrecognized timeout field; the field is timeout_s`. |
| `command timed out` | Requested deadline in seconds, when directly observed. |
| Claude `Manager tool unavailable or denied` | For the specific timeout-range validation only: `Bash not started: timeout_s must be 0 (default) or 1–120 seconds`. Other failures still opaque. |

Both arms passed all 12 GoHand end-to-end fixture cases (local mock provider) and six in-memory Claude MCP checks. All 12 raw Manager results per arm matched the same expected strings. Controls included an ordinary numerical exit 137, a failing pipeline member, a fake diagnostic on stderr, a successful command with an unknown timeout field, redirect, nonzero exit, and plain host timeout. Denials and synthetic private host errors stayed generic. Three pre-existing local test functions also passed per arm. Scope: macOS local Bash, not remote execution. The suffix is still model-visible text, not authenticated evidence. The test-specific context plumbing is not a production proposal.

## Does the distinction improve diagnosis?

[Plan](plan.md) · [questions](vignettes.json) · [system](system.txt) · [eight judgments](readers.jsonl). Fresh tool-free Claude Opus 5.5 CLI sessions, reversed orders, one turn, no session persistence or project access. Estimated total $0.082452, not billing. Hand-scored against the plan, not blinded. Questions adapted from the observed output forms; **not actual engineering trials**.

| Pair | Plain | Facts |
|---|---|---|
| Validation | Suspected policy, already suggested default timeout | Identified rejected range, gave valid alternative |
| Signal | Multiple causes possible; proposed rerun | Identified SIGKILL and proposed investigation, but assumed platform and too much about report creation |
| I/O | Already suggested checking worker and file | Identified open streams, overstated child ownership and also suggested rerunning |
| Ceiling | Recognized mismatch, listed possible causes | Identified cap; suggested background execution or asking for a change, neither established appropriate |

**4/4 vs 0/4** named the specific host distinction as established. This is a check on intelligibility of the extra text, not a performance score. The plain answers were often appropriately uncertain. Even a true fact invited unsupported inferences. The cleanest candidate is the range error; for I/O consider explicitly saying `holder unknown`. Don't infer cheaper or better recovery without actual paired tasks. No RStan rerun, no evidence of improved benchmark score.

## A different kind of error: a partial edit

The [archived migration](../failure/compound/migration-H.json) shows `sed: : No such file or directory`, then successful tests, overall `exit=0`. In the [exact image](../failure/trial.mjs), `/bin/sed` resolves to **BusyBox 1.38.0**, not GNU sed. A fresh offline non-root disposable container without mounts confirmed `sed -i '' -e s/old/new/ fixture` returned 1 yet changed `old` to `new`. Control `sed -i -e s/old/new/ fixture` returned 0 and also changed the file. The archived subcommand status itself was not recorded. Neither shell status nor a diagnostic tells us whether an edit took effect. No platform guess or automatic retry is warranted.

## Offline checks

From the root, `python3 -B knowledge/experiments/lab/diagnostics/audit.py` requires the four local archives. `python3 -B knowledge/experiments/lab/diagnostics/probe.py` needs local Go dependencies, not those archives, Docker or a model. Overlay input SHA-256 prefixes: local `9d482089f304df`, engine `145b8015499c5e`, claude_tools `d06bc84c8fdabc`, host `30cb741661ef1d`. The original overlay study made no changes to the harness, live registry or installed Manager.
