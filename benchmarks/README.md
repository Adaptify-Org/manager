# Manager vs the Harness Leaderboard

Local Harbor 0.24.0 evaluation of the current working tree's `manager harness`
(GoHand, `--shell --ephemeral --effort low --shell-timeout-s 900 -p -`) on one setup:
`zai-org/GLM-5.3-Flash:baseten` through the Hugging Face router. No interactive
login, saved chat, other agent, or provider fallback. This does **not** submit
anything to the [board](https://huggingface.co/spaces/harness-hub/harness-leaderboard).

The 900-second per-command ceiling applies to all benchmark tasks and is
recorded as `shell_timeout_s` in the plan. Harbor still enforces the original
whole-task deadline. A model may request a shorter timeout. Ordinary Manager
sessions retain their 120-second limit.

## From the repository root

Requires Go as specified in go.mod, Git, Python 3.12 with venv, a running
Docker daemon, and Compose v2 (`docker compose version`). The runner builds
static Linux binaries for arm64 and amd64. It uses Docker's native architecture
for Manager and its relay, including inside the original amd64 task images.
This keeps Go's garbage collector out of x86 emulation on Apple Silicon. The
task tools still require x86 emulation; use native x86-64 Linux for timing-sensitive
comparisons. The plan records `agent_arch`; detected runtime crashes are ungraded.
Use a dedicated disposable Docker host for real tasks: Harbor runs third-party
images, build instructions, verifiers and model-generated commands. Don't expose
host credentials, sensitive directories or private networks to the workloads.

```sh
make bench-setup      # once; install Harbor in benchmarks/.venv
make bench-test       # unit tests, no model or Docker needed
make bench-wait       # ~6s local waiting comparison, no Docker or inference
make bench-check      # Docker + mock API: Bash writes a file, Harbor grades it
make bench-smoke      # list the plan; no downloads or inference
make bench-compare    # public baseline only; caches ~10 MB on first use
```

### Fast development suite (not leaderboard tasks)

```sh
make bench-fast-check            # seven isolated fixtures, scripted, no paid calls
make bench-fast                  # same cases, paid GLM, starts immediately
make bench-fast TASK=recall      # one paid live case
```

Run from the repository root in Manager's embedded terminal. The suite uses
`benchmarks/.venv`, Docker, and a digest-pinned native Python image. First use
may download the image. No provider key is sent to a task. Live mode checks the
HF route and starts without a billing prompt. There is
no dollar cap. At most two cases run concurrently; 45s, eight model calls and
2,048 output tokens per call per case. These short development limits **do not**
apply to official runs. Never compare a scripted pass count with a model score.

Each completed suite prints its `benchmarks/results/<job>/report.md`. The plan
includes source, image, relay and Manager hashes. `summary.json` reports totals;
each task has `trajectory.json`, `result.json` and a process log on normal exit.
A setup or transport error aborts the suite; a directory missing its summary
is incomplete, not a score. A task deadline or call limit counts as a failure.
Only compare equal task sets, sources, route, effort, platform and limits, varying
one intended dimension. Keep every attempt. See [the validation report](FAST_REPORT.md).

### Independent planning on Terminal-Bench smoke tasks

`make bench-goldfish-smoke-check` runs two mock Harbor fixtures without inference.
`make bench-goldfish-smoke` in Manager's embedded terminal starts paid GLM low
inference immediately: one job, two agents, three trials each for Git webserver,
portfolio and RStan (18 total, concurrency one). Use the idle dedicated VM.
Original task images, instructions, memory limits (including RStan 8 GiB),
deadlines and verifiers apply. This is a separate harness comparison; not a
leaderboard score. The two arms use the same frozen Manager and relay binaries.

Both arms capture a bounded read-only initial snapshot of top-level Python, R,
C and header sources under `/app` inside the trial clock. Goldfish alone sends
one independent tool-free request with those sources, Manager's startup snapshot
and the task. This overlaps the first author request, not the entire exploration.
The second author request waits for the suggestion and receives up to 900
characters once. There is no guarantee this precedes an edit; a single-response
author can finish without delivery. No hidden verifier material is supplied.
Both roles share the original agent deadline and 429 backoff budget. No retries
of whole trials. See `plan.json`, `comparison.json` and each trial's
`agent/planning.json` for delivery and usage. Harbor totals include both roles;
`trajectory.json` contains the author only. An incomplete job is not a score.

`make bench-goldfish-batch BATCH=1` (1 to 5, optional `TRIES=2`) runs the same
paired comparison on two or three mid-difficulty tasks, about an hour each, also
paid. `make bench-goldfish-pool` sums the completed batches per task. Each batch
builds Manager from the working tree, so arms are paired within a batch only.

### Planning before implementation

`make bench-planning-check` exercises all four policies with scripted responses.
`make bench-planning` immediately uses signed-in Claude CLI quota for 16 synthetic
trials, at most eight decisions and 45 seconds per trial including any planning.
See [planning results and first-draft replay](PLANNING_REPORT.md). No change to
ordinary Manager sessions or the official benchmark.

### Independent review at a coding handoff

`make bench-goldfish-check` runs scripted controls. `make bench-goldfish` uses
signed-in Claude CLI quota immediately for a separate 16-handoff pilot (eight
decisions and 45 seconds shared by author and reviewer per handoff). No daily
prompt or tool change. See [policy results and audit](GOLDFISH_REPORT.md).

### Shell output preview comparison

See [the shell preview report](OUTPUT_REPORT.md). `make bench-output-measure`
compares seven formats locally using the GLM tokenizer. `make bench-output-check`
runs the Docker controls. `make bench-output` runs the two baseline-interface
builds against paid native GLM (at most 64 paid requests).
These targets do not install Manager or change the daily agent prompt.

### Optional memory-event comparison (Linux development sandbox only)

```sh
make bench-memory-check   # scripted controls; deliberately triggers small sandbox OOM kills
make bench-memory         # native GLM; four paid coding trials in Manager’s terminal
PYTHONPATH=benchmarks benchmarks/.venv/bin/python benchmarks/memory_lab/evaluate.py --audit benchmarks/results/memory-check-<id>
```

Use an idle, disposable ARM64 Docker VM with cgroup v2 and the pinned fast-suite image
already present. Each sandbox uses one CPU, 192 MiB, no swap, no host mounts, no network,
no added capabilities, and an isolated cgroup namespace. The native coding task receives
no memory hint. Two rounds reverse the order of the current build and an isolated Go
overlay. The experimental build appends one line only when `memory.events.local` shows
an increase in `oom_kill` while Bash ran. No process attribution, retries, automatic
intervention, or change to shell semantics. A background process in the same group may
trigger the notice, and delivery is only at command return, not as the kill occurs.

The scripted pair checks every model-visible result against a host-side reading of the
same kernel counter. The separate live pair uses up to 32 paid requests, 2,048 output
tokens per request, 45 seconds per attempt; no local dollar cap. No installation or
official task changes. See [RStan investigation](RSTAN_REPORT.md).

### Optional history search: native GLM screening only

The daily coding target is **Opus 5.5 or stronger**. GLM is a low-cost development
screen, not the daily coding model or evidence of equivalent performance. Keep the
agent in control: no automatic history injection, mandatory planning, prompt hints,
extra inference or model fallback. Require separate evaluation on the intended
coding tier before promoting an experimental search change.

```sh
benchmarks/.venv/bin/python benchmarks/search_lab/build.py  # once on ARM64, no installation
make bench-search-check   # free native tool-call fixture
make bench-search         # interactive, paid HF GLM; requires a private terminal
```

Uses the unchanged `handoff_release` task, two search builds, two rounds in
reversed order. Four trials, max 32 requests at 2,048 output tokens each, 45s
per trial. No dollar cap. The API key remains on the host. This reuses the
standard GLM client, without Claude CLI or text-to-command translation. A
successful run prints the second round's `comparison.json` location; it includes
both rounds, failed attempts, usage and costs where available. `trajectory.json`
and the recorded interface per task support inspection. The scripted fixture
checks transport and grading, not model reasoning. See [the search report](SEARCH_REPORT.md).

`make bench-wait` uses real local Bash and a scripted loopback provider. It
compares foreground execution, 100 ms file polling, and a background worker
signaling completion through a Bash FIFO. Each runs the same six short jobs
in rotating order. The test verifies output, a single start per job and model
request counts; elapsed medians are reported, not used as a flaky pass/fail
threshold. This isolates waiting overhead, not model decisions, network latency,
long-running timeout recovery or leaderboard performance.

The three Terminal-Bench smoke tasks are `configure-git-webserver`,
`portfolio-optimization` and `rstan-to-pystan`. For sequential execution
allocate 4 CPUs and 10 GiB to Docker. The runner checks each task against the
VM and checks the public Baseten route before starting. It never silently
skips tasks or changes task resource limits. The former `:zai-org` provider
is retired; Baseten is an admitted GLM provider on the board.

On macOS, if a dedicated `manager-bench` Colima profile exists, this runner
uses it without changing your Docker context. Explicit `DOCKER_HOST` or
`DOCKER_CONTEXT` wins. To stop it use `colima stop manager-bench`; to restart
use `colima start manager-bench --activate=false`. To create the profile on a
fresh machine from this checkout:

```sh
mkdir -p benchmarks/results
colima start manager-bench --activate=false --cpu 4 --memory 10 --disk 35 --mount "$PWD/benchmarks/results:w" --port-forwarder none
```

On Apple Silicon, `--vz-rosetta` may improve AMD64 tool throughput. Verify the
active handler inside the dedicated VM: `colima ssh --profile manager-bench -- ls /proc/sys/fs/binfmt_misc`.
If Colima falls back to QEMU despite Linux Rosetta being installed, stop the
idle benchmark VM only and start that existing VZ instance via Lima:
`LIMA_HOME="$HOME/.colima/_lima" limactl start --tty=false --rosetta colima-manager-bench`.
Check the handler and the benchmark Docker socket again after restarts.

The check runs a synthetic fixture, not a benchmark. It verifies 15 mock model
requests, initial workspace data, repeated Bash output, working-note replacement,
revision lookup through `history` and a passing verifier reward. It may pull
`debian:bookworm-slim`. If Compose is not on the system, the runner also
recognizes an optional local plugin at `benchmarks/.cache/docker/cli-plugins/docker-compose`.
It uses the active Docker host with a separate Docker config in that case.

### Live inference costs money

**Running a live command starts paid inference without a separate confirmation.**
This includes `make bench`, `make bench-rstan`, `make bench-rstan-memory`, and the
live development suites. Checks and plan-only runs do not use paid inference.

Live Harbor jobs retry only explicit HTTP 429 rejections, not timeouts or
other provider errors. Retries resend the same model request, not the shell
command or trial. Backoff is 2, 4, 8, 16, then 32 seconds per request. A longer
`Retry-After` (seconds or HTTP date) takes precedence. Total scheduled sleep is
capped at 120 seconds per trial and counts against the original Harbor deadline.
If the next wait would exceed the budget or the fifth retry is rejected, the
provider error remains ungraded. The short development suites do not retry.

`plan.json` records the policy as `provider_429`. Trial `agent_result.metadata`
counts completed calls separately from `rate_limits`, which lists rejected call
numbers, scheduled delays and whether each retry started. Scheduled delay is not
elapsed time: cancellation can end a wait early. No provider response body or
raw header is saved in these records.

For an interactive nine-trial Terminal-Bench smoke run, in zsh or Bash:

```sh
make bench
```

`make bench-rstan-memory` runs only the memory-event candidate on the official
RStan task three times, sequentially, using paid inference. Its
historical control is the three RStan attempts from `20261219-161733-514400-smoke`,
not a concurrent control. Temporary overlays reproduce that exact Manager binary
before adding the notice. The launcher checks both binary hashes and the relay,
keeps normal builds untouched and records the experiment in the job plan.
`make bench-rstan-memory-check` runs only the free Harbor fixture.

`make bench-rstan-box` adds the box snapshot to the memory notice at the
original 8 GiB. `make bench-rstan-32gb` runs three sequential paid trials
with the same box and notice but a **nonstandard** 32,000,000,000-byte
(29.8 GiB) limit and no swap. Use an idle dedicated VM with four CPUs and
34 GiB of RAM. This changes neither the task source nor the 8 GiB commands.
The large run verifies the actual memory and swap limits before inference,
saves them in the trial's `agent/memory-limits.txt`, and labels the job
`rstan-32gb` instead of generating a leaderboard comparison. Its `-32gb-check`
variant (`make bench-rstan-32gb-check`) tests the RStan startup snapshot and
runs a mock Harbor fixture without paid inference.

To diagnose RStan alone, `make bench-rstan` uses the same model,
image and task limits but runs only `rstan-to-pystan` three times. This is a
separate job, never a replacement for attempts in an earlier smoke score.

On macOS, run `make bench-login` once in Manager’s embedded terminal to save or
replace a [dedicated inference-only token](https://huggingface.co/settings/tokens/new)
in macOS Keychain. `make bench-logout` removes just this benchmark entry; it does
not revoke the token at Hugging Face. Neither command starts a benchmark.

Alternatively, start a benchmark normally. Interactive
runs use `HLB_TOKEN` if supplied, then the saved Keychain entry on macOS, then a
hidden prompt. Paste only the `hf_` value without quotes or terminal borders.
Enter alone cancels; bad formatting prompts again before starting trials. This
local check does not verify permissions or credit. Saving a new paste is opt-in
(default **no**); there is no plaintext fallback. macOS may ask for access.

Set a
provider-side spending limit; there is no local cap. A completed official run prints
the task-matched leaderboard comparison automatically. Automation never reads Keychain.

For automation, supply `HLB_TOKEN` through a secret manager and use `LIVE=1`
(or Python `--live`), e.g. `make bench-smoke LIVE=1 TASK=portfolio-optimization`.
Never put a token in a command-line argument, repository file or chat message.

Each job prints the output directory. Compare one completed job (replace the
example directory with the one printed):

```sh
make bench-compare JOB=benchmarks/results/REPLACE_WITH_JOB_DIRECTORY
```

`bench-compare` takes the exact task set from that job. Without `JOB`, select
published results with `BENCHMARK=deep-swe` or `STAGE=full`. A missing value
is `-`, not zero. USD is shown only when the upstream provides numeric usage
costs on every call. Agent seconds exclude setup and verification. Local
scoring uses `reward >= 1`, including graded agent timeouts and ordinary nonzero
exits. Detected runtime crashes invalidate the job even if the verifier passes.
The report refuses incomplete jobs, missing/negative rewards, infrastructure
errors, duplicates, and mock jobs rather than silently dropping attempts.

| Target | Terminal-Bench 2.1 (default) | `BENCHMARK=deep-swe` v1.1 |
| --- | ---: | ---: |
| `make bench-smoke` | 3 | 3 |
| `make bench-pilot` | 50 | 48 |
| `make bench-light` | 87 | 50 |
| `make bench-full` | 87 | 108 |

Default: one attempt and one concurrent trial. All four staged targets **preview**
unless given `LIVE=1`. For example `make bench-pilot BENCHMARK=deep-swe` lists
48 tasks. For multiple task filters or concurrency, use `make bench-build` then
`benchmarks/.venv/bin/python benchmarks/run.py smoke --help`. Large runs can
take days and consume substantial disk space and inference credits. There is
no local dollar or token budget. The official full comparison uses three
attempts per task; a small smoke sample cannot establish a rank.

## Private competitiveness check

`make bench-screen` displays published GLM-low baselines on the exact
[community light tasks](https://huggingface.co/spaces/harness-hub/harness-leaderboard/blob/592c697756e321258d1abce0db633780a3bdf2aa/hlb/data/community_light.json)
(version 2026-12-18b), without model calls. The smoke tasks test integration,
not competitive ranking. Preview the two screening jobs with `make bench-light`
and `make bench-light BENCHMARK=deep-swe`. Only add `LIVE=1` after checking
resources and inference budget. Each needs one attempt per task with the same
Manager build. Compare both completed job directories using:

```sh
make bench-screen TB_JOB=benchmarks/results/TB_JOB_NAME SWE_JOB=benchmarks/results/SWE_JOB_NAME
```

The report gives equal weight to the pass rates on the 87 Terminal-Bench and
50 DeepSWE tasks, not to the 137 individual tasks. It rejects incomplete sets,
mixed builds and mock runs. Published harnesses have three scored attempts per
task; a one-attempt local result is noisy. This only tests one setup. The
[official promotion rule](https://huggingface.co/spaces/harness-hub/harness-leaderboard/blob/592c697756e321258d1abce0db633780a3bdf2aa/hlb/community_eval.py)
uses a paired statistical comparison across GLM low, DeepSeek low and Inkling
2 Mini max. There is no fixed qualifying percentage. Do not present private
results as an official leaderboard position.

## What runs and what is saved

- [datasets.json](datasets.json) copies the repositories, commits and task lists
  from the [pinned Space metadata](https://huggingface.co/spaces/harness-hub/harness-leaderboard/blob/592c697756e321258d1abce0db633780a3bdf2aa/hlb/data/benchmarks.json).
  Harbor obtains tasks from those commits and manages task timeouts, networks,
  containers and graders. DeepSWE requires Harbor's offline agent and separate
  verifier support, including sufficient Docker resources and egress controls.
- [manager_agent.py](manager_agent.py) installs Manager and the [relay](relay/main.go)
  inside each trial. The local relay listens only on container loopback. Model
  requests travel over `docker exec` stdio, so offline tasks do not need a
  network exception. The host checks the model and effort, supplies the pinned
  context window (1,048,576) and reply limit (131,072), and calls the fixed HF
  endpoint. Only a dummy key enters the container. Live model input includes task
  data, prompts and tool results. The adapter uses a private Compose helper in
  the pinned Harbor version; retest before upgrading.
- `benchmarks/results/<job>/` contains `plan.json`, Harbor configuration, locks,
  trial rewards, timings, agent logs and model-visible ATIF trajectories
  (`<trial>/agent/trajectory.json`). The agent version is a prefix of the
  binary SHA-256. Trajectories are reconstructed from replies and subsequent
  observations, not a raw trace. Interrupted runs can have partial records.
  Treat logs as sensitive; these directories, binaries, caches and the venv are
  ignored by Git. No public upload is performed.
- [compare.py](compare.py) verifies the SHA-256 of the [frozen v0.1.18 trials](https://huggingface.co/buckets/harness-hub/harness-leaderboard/tree/releases/v0.1.18/20261217T171304Z)
  and uses the board's `pass`/`fail` verdicts, excluding `infra-excluded` rows.
  Comparisons are **per benchmark**, not the board's combined macro-average.
  This is a local approximation, not an official score: Docker differs from HF
  Sandbox, published trials may mix approved providers, and this runner does not
  reproduce the board's retry policy, answer-access review or confidence intervals.
