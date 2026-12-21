# Context lab: paired comparison

This experiment is separate from the GLM fast benchmark and official Harbor jobs. It uses a restricted, stateless Claude Code CLI actor as the decision model. Manager still runs all tools in the offline task sandbox. No model login goes into the container. `base` uses Bash with editable files and `history`; `unified` uses Bash and `context` (notes plus archive retrieval). The build uses Go overlays and does not install an application. The two variants differ in tool descriptions, system text and available context operations. This is a package comparison, not a way to attribute an effect to one prompt sentence.

## Procedure

Use the benchmark Python environment, the pinned image already present from `make bench-fast-check`, and an ARM64 Docker daemon. From the repository root:

```sh
benchmarks/.venv/bin/python benchmarks/context_lab/build.py
export PYTHONPATH=benchmarks
cases=recall,observe,evolve,latest,noise,multi,handoff
benchmarks/.venv/bin/python benchmarks/context_lab/evaluate.py --paired --tasks "$cases"
```

This runs two **scripted** rounds, not inference. Add `--claude` only to start an authorized live experiment. The live option immediately consumes quota from the signed-in Claude CLI. It does not prompt or use the Hugging Face key. Seven tasks × two variants × two rounds = 28 scored attempts, up to 224 actor decisions. One decision per restricted CLI invocation, low effort, no built-in tools, hooks, external MCP servers or saved actor sessions. Check the actual model identity in the decision logs. Actor time includes subprocess startup. The 45-second per-agent limit and eight-decision cap apply to each trial; CLI output limits differ from the GLM runner. Reported Claude list prices are **not** subscription charges. Do not mix the two providers’ results.

The `--paired` switch excludes recurring observations and reverses the order within each pair in round two. A lock covers both rounds. Each round creates one fresh results directory with a linked `paired_id`. Each task has its own files and output checks. A timeout, malformed reply, exhausted budget or wrong answer remains a failure; an interrupted run is incomplete. Do not rebuild, edit inputs, or launch another benchmark while running.

Use the two printed paths in order to audit complete pairs without further inference:

```sh
benchmarks/.venv/bin/python benchmarks/context_compare.py "$first" "$second"
```

The audit checks paired plans, builds, task coverage, recorded decision counts, model identity, and token/list-price totals against the decision logs. It does not rerun or rescore tasks. Inspect `invalid.txt`, `lab-steps.json`, `decisions.jsonl`, and `requests.jsonl` for failure analysis. A valid process exit alone is not a pass.

## Interpretation

`recall` explicitly asks for a note and archive retrieval. The additional `handoff` task checks a first implementation in a separate grader, a specific replacement note, removal of a reserved prefix from working messages and the submitted source file, its return in a later history result, and a second implementation against a revised specification. These are mechanics tests, **not** evidence of voluntary memory use. The checks cannot rule out every alternative place to save data. `observe` checks stage count, unchanged worker and resulting sequence; it cannot prove the model actually read every intermediate file. Inspect the decisions before crediting a strategy.

Report the original six tasks and the additional handoff separately. Prefer verified successes before costs and latency. Compare speed on pairs that both solved; early failures can otherwise make a weaker variant look faster. Repeated inputs are not independent new problems.

See the [focused adapter and history search report](../SEARCH_REPORT.md) for the separate `--search` comparison.
