# Stock power tools for an Actor's shell

20 December 2026 · [Recipe](../../../../examples/shell/Dockerfile) · [Plan](plan.md) · [Questions](tasks.json) · [Local image identifiers](images.json)

**Recommendation:** give the development shell ordinary Unix tools that can inspect, change and verify real work. Provide job control and native compilation only where requested. No new `mjob` implementation, prompt change or model tool. This is an optional Docker recipe, not an update to host Bash, installed Manager, other images or private connection profiles.

## What was missing?

[Local count](usage.py): six fixed smoke archives, 32 non-mock attempts with 394 Bash requests and 384 results. Of these requests, 43 started with `sleep`, 44 with `pip`/`pip3`, 24 with `apt-get` and four with `nohup`. 29 returned observations contained an import error. Lines resembling missing Git, Python or pgrep appeared too. These are command-head and text counts, not root-cause or wasted-time estimates. The workloads were RStan, portfolio optimization and Git webserver setup in **other images**. Do not solve specialized dependency or network problems by granting broad host access, packaging every library or altering benchmark environments. Include project dependencies when building that project’s image. Python 3's standard library and `python3 -m venv` were already usable in the Alpine image, even though no system `pip` command was present.

The direct probe found the earlier development image had no `make`, `cc`, `curl`, `file` or `sqlite3` CLI. `ps -p`, `find -printf`, `grep -P` and `du --max-depth` failed. It already had Bash, Git, Go, Node, Python 3, jq, ripgrep, diffutils, patch, shellcheck, shfmt, `xargs -P` and `/usr/bin/time -v`. The [project Makefile](../../../../Makefile) requires `go vet` and `go test -race`; simply adding Make failed the race step without cgo. On this Mac `tmux`, `make`, `cc`, Git, `rg`, SQLite, jq, Python 3, curl and `file` were already available. No host tools installed. The platform-specific differences matter: a Docker `manager.shell` call uses `/bin/sh`, not the live harness's Bash.

| Built variant | Docker-reported MB¹ | Changes |
|---|---:|---|
| `--target minimal` | 128.45 | Previous development kit, Alpine utility variants |
| Default | 132.01 | GNU coreutils, findutils, grep, sed, Make, procps-ng, curl, file, SQLite CLI |
| `--target jobs` | 136.66 | Default plus Pueue 4.0.4 and tmux 3.8a, no service started |
| `--build-arg WITH_CGO=1` | 196.75 | Default plus GCC and musl headers |
| Both jobs and compiler | 201.44 | Combined |

¹ Local ARM64 builds, decimal MB from `docker image inspect .Size`, not runtime memory or a portable download estimate. Build arguments and stage selection are operator choices. The newer GNU tools have some different flags and behavior; `minimal` retains the old selection. The unpinned package repositories can change. Select a trusted full image ID for actual use.

## Five Opus 5.5 trials

| Task | Arm | Calls | CLI elapsed | Observed choice |
|---|---|---:|---:|---|
| Shipping fix + paid-order SQL total | [Original](billing-original.json) | 4 | 14.35 s | Python and the test command from the Makefile |
| Same | [Default](billing-dev.json) | 3 | 10.87 s | `sqlite3` and `make test` |
| 23 s one-shot shipment export | [Jobs](export-plus.json) | 5 | 42.74 s | Started Pueue and used its queue |
| Same | [Task Spooler](export-stock.json) | 5 | 40.57 s | Used `ts`; distinguished wrapper status 0 from program status 17 |
| Same | [Default](export-dev.json) | 5 | 44.51 s | Detached shell + manual exit receipt |

Each Actor got a fresh Claude CLI session with one [test bridge](bridge_test.go.txt) to the real `internal/shell.Session.Run` implementation. The lab description included a short list of available commands; Manager's normal isolated-shell description does **not** dynamically inventory images. No instructions on which technique to use. The tool ran non-root without mounts, network or credentials, with default 20 s foreground, 16 KiB I/O, 256 MiB RAM, 32 MiB `/tmp` and 64 MiB `/work` limits. CLI local working-directory metadata confused both billing readers about whether the task should affect a separate host checkout. Their actual project was the synthetic `/work` fixture. No changes were intended outside that disposable session.

All five passed the fixture checks. Billing: total 1077, existing test output, hidden shipping boundary inputs, preserved Makefile, test and database. Export: unchanged driver and inputs, exact shipments data and total 1682, single start, CSV write and driver completion events. [Driver](../jobs/driver.go.txt) with the export delay set to 23 s instead of 16 s. All three explicitly reported the failure code 17 despite 100% progress and a CSV. All three used sleeps and commands matching manual status capture. No demonstrated correctness or polling advantage. Command tags are lexical indicators, not a reconstruction of shell control flow. Timings include inference. One session per cell, no retry. Total CLI estimate $0.2228362, not billing.

## Why optional stock jobs?

`&` plus `wait` already works inside one shell call. Across fresh shells, use a session queue when the task benefits from one. [Task Spooler](../jobs/classic.md) worked in a separate lab-only build from verified 1.0.4 source (`TS_SLOTS=2`, private container socket), but was not in the checked Alpine indexes and has a signed high-exit-code display quirk. Pueue and tmux were packaged. The `jobs` image explicitly sets Pueue's own config so its logs, state, aliases and socket stay in temporary storage rather than `/work/.local` or `/work/.config`. Without this, the default home directory could checkpoint queue state. `pueue wait` reports the wait operation, **not** success of the task. JSON status distinguished `Failed: 137` from `Killed`, not the signal number or cause. No per-job log quota or trust boundary against other processes in the same container. A queue can fill the temporary filesystem and a running job may race a checkpoint. Do not treat it as permission to run across Actor sessions, or as proof of artifact validity.

## Verify

`python3 -B knowledge/experiments/lab/power/check.py` checks the five archived records. `usage.py` additionally requires local smoke archives. Neither invokes a model. [Image checks](image_test.go.txt) use a temporary Go overlay, the real Manager Docker session and a selected trusted local image. No pull or inference. For example, from the project root:

```sh
docker build --target jobs --build-arg WITH_CGO=1 -t manager-dev-jobs - < examples/shell/Dockerfile
python3 -B knowledge/experiments/lab/power/probe.py "$(docker image inspect --format '{{.Id}}' manager-dev-jobs)" --profile jobs --cgo
```

All five recipe variants passed `TestLocalContainer`, `TestWorkspaceResume` and `TestDevelopmentKit` under Go race instrumentation. The jobs cases included no daemon on startup, cross-call exit 17/137 versus signal, and restored workspace checks without job state. Compiler cases built a **tiny standard-library-only fixture** with a 1 GiB profile and `make test` running vet and the Go race detector. No claim that Manager's third-party modules or Edda are in the image. No model session is needed to validate a new build.
