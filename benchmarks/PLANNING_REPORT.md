# Planning before implementation · 20 December 2026

**Keep planning optional.** One small live pilot showed fewer rewrites with a fresh independent approach, not more verified final solutions. None of the four voluntary whiteboard opportunities was taken. This does not measure private reasoning or establish that a dedicated planner is generally worthwhile.

[Live run](results/planning-claude-e469d01a/plan.json) · [metrics](results/planning-claude-e469d01a/summary.json) · [first-draft replays](results/planning-claude-e469d01a/first-drafts.json) · [scripted controls](results/planning-check-dfd28639/audit.json).

| Policy | Explicit plans used | First draft passed | Final passed | Writes | Decisions | Agent s | Input | Output | Estimated USD |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Freehand | 0 | 3/4 | 4/4 | 6 | 10 | 43.623 | 26,430 | 7,915 | 0.0092415 |
| Optional whiteboard | 0 | 3/4 | 4/4 | 8 | 12 | 40.374 | 33,029 | 6,307 | 0.0097569 |
| Required author plan | 4 | 3/4 | 4/4 | 7 | 15 | 51.076 | 39,253 | 7,938 | 0.0118166 |
| Independent Goldfish plan | 4 | 4/4 | 4/4 | 4 | 12 | 45.489 | 25,237 | 7,710 | 0.0089000 |

## What ran

One attempt per policy on each of four new synthetic tasks: integer pagination, stable top-k under memory pressure, scheduling with replacement and simultaneous events, and lazy decoding of split binary frames. Arm order rotated across tasks. Manager `46d42f1c02b62a57` ran in network-disabled 128 MiB non-root Docker workers. All roles used restricted stateless Claude Haiku 5.5 (`claude-haiku-5-5` low, CLI 2.1.328). No fallback, substitutions, provider retries, malformed attempts or deadlines. Seconds sum trial time including decision subprocess startup, not grader or setup time. Price estimates from Claude CLI are not subscription charges. Total live decisions: 49, estimated $0.039715.

In this lab only, a text adapter accepts WRITE (save Python via Manager Bash and run the supplied check), BASH or DONE. Initial author requests contain the same task, stub, check, and worker size. Freehand has no extra planning step. Optional PLAN replaces a short persistent note at any decision. Required adds one planning call with the initial author context. Goldfish adds one tool-free call with the task packet alone, no author history, hidden tests or grading results. Both use the same brief. Authors see the resulting note or suggestion on every subsequent decision. There is no separate development history on these greenfield tasks. All roles share eight decisions and 45 seconds. Each decision starts a fresh CLI process, so required vs independent compares planning context and attribution, not model diversity. Four of four required and three of four independent responses exceeded the 600-character limit and were clipped on delivery. The runs measure this bounded variant.

## Why first drafts mattered

After observing rewrites, we independently replayed the first WRITE of each live trial in fresh sandboxes. This was an exploratory measurement, not a predeclared primary endpoint. All 16 first writes had a corresponding tool result. All 16 final files matched the last WRITE. The original smoke tests caught all three bad drafts: a nonexistent heap import (freehand), an undefined heap function (required), and incorrect split-frame handling (whiteboard). Their authors repaired them. No hidden-only defect distinguished the arms. The optional author wrote the same passing pagination code four times. The number of writes does not measure time spent thinking. The final hidden probe cgroup peaks were 9.67–9.88 MiB across all arms. The ranking probe exercised 160,000 rows with 1 KiB payloads.

All four Goldfish-assisted implementations passed on the first write without revisions. This saved two writes relative to freehand but used two more decisions overall and 1.87 more agent seconds. The accuracy difference is one first draft. This is not a reason to require independent planning or infer that the optional board caused extra work. More difficult multi-file, multi-turn tasks and repeated paired runs would be needed. No RStan, daily-model or leaderboard claims.

## Run and inspect

`make bench-planning-check` is scripted. `make bench-planning` immediately uses signed-in Claude CLI quota (up to 128 decisions). Requires the benchmark Python environment, an idle Docker VM and the same pinned Python image as the fast suite. Each run saves its plan, decisions, requests, submitted files, public check and isolated hidden results. Scripted and live results are separate. After a new job:

```sh
PYTHONPATH=benchmarks benchmarks/.venv/bin/python benchmarks/planning_lab/audit.py JOB
PYTHONPATH=benchmarks benchmarks/.venv/bin/python benchmarks/planning_lab/audit.py JOB --first
```

Replace `JOB` with the printed directory. Audit output is exclusive-create. `--first` runs submitted Python only in fresh isolated containers; neither audit command calls a model.
