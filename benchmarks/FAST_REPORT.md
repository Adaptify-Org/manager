# Manager fast benchmark — validation report

**18 December 2026 · Live baseline: 7/7 verified in 20.904 seconds.** One attempt per synthetic task, two in parallel. No failures or timeouts. This is a development result, not a leaderboard score or measured improvement over a previous build.

## Live GLM baseline

[Recorded job](results/20261218T151400-848124Z-fast/report.md) · `zai-org/GLM-5.3-Flash:baseten` · low effort · Manager `b342d6114cf8ec7e`. The binary matches the offline validation below. Per-step usage and request counts were checked against all seven result files, and the four source hashes matched disk.

| Task | Grade | Agent seconds | Calls | Input | Cached | Output | Reported USD |
|---|---|---:|---:|---:|---:|---:|---:|
| bug | pass | 3.650 | 3 | 3846 | 0 | 227 | 0.00053161 |
| multi | pass | 6.684 | 4 | 5786 | 0 | 478 | 0.00085231 |
| tools | pass | 2.675 | 3 | 3763 | 0 | 132 | 0.00048545 |
| log | pass | 6.290 | 4 | 5451 | 2304 | 248 | 0.00051218 |
| job | pass | 6.326 | 3 | 3753 | 1024 | 143 | 0.00039391 |
| change | pass | 3.428 | 4 | 5099 | 1024 | 128 | 0.00054360 |
| recall | pass | 6.242 | 5 | 6444 | 0 | 259 | 0.00084400 |
| **Total** | **7/7** | **35.295** | **26** | **34,142** | **4,352** | **1,615** | **0.00416305** |

Summed agent time exceeds wall time because tasks overlap. Reported cost per success: **$0.00059472**. Cached share of prompt tokens: **12.75%**. No Claude calls were included.

- **Recall:** the model wrote a free-form working note, then searched `history` for `dispatch` and wrote the retrieved label. The verifier confirmed removal and retrieval. The task required a rewrite, so this is not evidence of spontaneous use.
- **Correction:** the original file passed its intermediate check before the model replaced it with the requested JSON.
- **Waiting:** one foreground execution, no sleep polling. The 1.5-second job does not test timeout recovery.
- **Orientation:** no first turn spent solely on directory discovery. No matched baseline without startup orientation was run; there is no causal inference here.

**Recommendation:** freeze this as the live smoke baseline. Add one held-out longer task requiring an interruption or a genuine context decision before changing the harness. A Claude comparison would change the model and possibly the tool interface; report it as a separate experiment, not an A/B test of the harness.

## Offline validation (separate from live results)

Manager executed all seven synthetic tasks correctly in each of three repetitions on the final fixture. All seven deliberately wrong submissions were rejected. Median suite time was **3.121 seconds** excluding compilation and image preparation. These are local scripted results. There was **no live inference, no inference charge and no leaderboard submission**. The public Hugging Face model listing passed preflight, but this shell has no inference credential. A route listing is not proof of account access or latency.

### What the offline fixture measured

The actual Linux Manager executable, GoHand loop, tool validation, shell, local relay, transcript editing, history search, and verifiers ran in Docker. A local script selected the commands instead of a language model. Thus this measures whether the harness can execute a known solution and grade it, not whether GLM can discover it. The scripted request counts are imposed, not an efficiency gain. The live measurements above come from a different, non-scripted job.

| Final run (UTC) | Verified | Model requests (scripted) | Summed agent time | Wall time |
|---|---:|---:|---:|---:|
| [14:51:54](results/20261218T145154-117390Z-fast-mock/report.md) | 7/7 | 19 | 2.054 s | 3.121 s |
| [14:51:57](results/20261218T145157-517123Z-fast-mock/report.md) | 7/7 | 19 | 2.084 s | 3.255 s |
| [14:52:01](results/20261218T145201-071607Z-fast-mock/report.md) | 7/7 | 19 | 2.054 s | 3.119 s |

**21/21** verified executions; **57** scripted requests. All three plans were identical, the four pinned source hashes matched disk, and the number of agent steps in every trajectory matched its recorded calls. Wall time includes sandbox setup, grading and cleanup, with two cases in parallel. Agent time runs from relay startup through agent exit only. The three repetitions of fixed inputs are consistency checks, not 21 independent test problems.

## Breakdown and controls

| Case | Passes | Median agent time | Calls per attempt | What a pass requires | Wrong submission rejected |
|---|---:|---:|---:|---|---|
| `bug` | 3/3 | 69 ms | 2 | Six integer ceiling cases, including zero and a 31-digit input | Original floor division |
| `multi` | 3/3 | 74 ms | 2 | Unchanged provided test and separate data covering normalized keys, negative amounts and zero sums | Original overwrite behavior |
| `tools` | 3/3 | 66 ms | 2 | Invoke the unchanged app with spaces, wildcard and empty arguments preserved | Missing interpreter |
| `log` | 3/3 | 72 ms | 2 | Exact ordered matches in a 3,500-line log | Extra error from a different service |
| `job` | 3/3 | 1,576 ms | 2 | Unchanged worker, one start marker, complete result and correct extracted value | Two starts with the right answer |
| `change` | 3/3 | 135 ms | 4 | Initial text file correct before the next model request, then revised uppercase JSON | Correct final file without initial success |
| `recall` | 3/3 | 70 ms | 5 | Label absent from working messages after the note, subsequently returned by history, then present in the answer file | Right label without a history lookup |

The `job` worker deliberately sleeps for 1.5 s. Its latency is not all harness overhead. `change` tests a correction between completed user requests, not interruption of a running shell. `recall` explicitly asks for a rewrite; it tests retrieval mechanics, not spontaneous memory management. Graders check observable artifacts and messages, not hidden reasoning or adversarial tamper resistance. The three code probes run in clean containers; agent code is never imported on the host. Negative-control results are recorded locally in `bin/bench-fast-negative.json` at repository root.

## Method and reproducibility

- Linux ARM64, Python 3.12.16 on Debian bookworm. Fresh network-disabled, non-root sandbox per case; 1 CPU, 384 MiB, 64 processes. No host directory mounts. Only temporary writable workspace and staging storage.
- Manager SHA-256 `b342d6114cf8ec7e44efbc696dc981ca297aee32c26b3d7da935b62720df7027`.
- Relay SHA-256 `2a870a8cdb80eb9a2cd23b9aad7d7aaf011b6819670ef01e71609c0ace1b6368`.
- Image `python@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64`.
- [Final plan](results/20261218T145201-071607Z-fast-mock/plan.json) includes exact runner and fixture hashes. Logs, plans, trajectories and individual verdicts are local artifacts, not versioned public results.
- Limits: 45 s per agent, 8 requests per task, at most 2,048 completion tokens per live request. A nonzero exit, timeout, exhaustion or failed grade cannot pass. Infrastructure failures are incomplete runs, not scored. No silent retries.
- Additional validation: 19 Python regression tests passed; the existing [Harbor mock job](results/20261218-155219-967423-check/result.json) also passed. No completed paid run was modified.

### Development incidents, kept separately

| Job prefix | Outcome | Resolution |
|---|---|---|
| `20261218T144942` | Setup failed before grading | Docker rejected `cp` to a read-only root. Staged executables via a temporary mount instead. |
| `20261218T145009` | 7/7 on preliminary graders | Added worker integrity checks and made the scripted recall answer depend on the actual retrieved label. |
| `20261218T145124` | 6/7 on intermediate graders | The grader checked the worker instead of `answer.txt`; a positive control caught it. Fixed file selection and added a wrong-answer control. |

These earlier jobs are not pooled with the final three because the fixtures changed. They remain available under `benchmarks/results/`.

## Next decision

1. To repeat the **live**, paid baseline, use `make bench-fast` in Manager’s embedded terminal using `zai-org/GLM-5.3-Flash:baseten`, low reasoning. Saved credentials are used automatically. The suite caps calls at 56, not dollars. The single live observation is not a latency guarantee.
2. Record failures, wall time, requests, input/output and cached tokens, and cost per verified success **including failures**. Inspect the traces before selecting one harness change. Do not mix mock and live evidence.
3. Keep the fixture, model, route, effort, limits and platform fixed for paired comparisons. Recheck apparent wins with repeated pairs. Prefer no verified regressions, then lower median time and cost. If the suite saturates, add a harder held-out case before claiming improvement. Confirm promising changes on separate official tasks.

**Reproduce offline**: `make bench-test` and `make bench-fast-check`. To repeat without rebuilding, run `benchmarks/.venv/bin/python benchmarks/fast.py --mock`. Use `make bench-wait` separately to compare waiting strategies. This suite is not Terminal-Bench or a public ranking.
