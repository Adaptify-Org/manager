# Can an Actor discover supervised work through Bash?

20 December 2026 · [Protocol](plan.md) · [Task text and order](tasks.json) · [Exact Bash schemas](arms.json) · [Offline checks](check.py) · [Stock Bash, Task Spooler and tmux](classic.md)

**Yes, in all three CLI opportunities.** Each fresh Opus session offered `mjob` checked its help on the first Bash call, then successfully launched the requested program(s) on the second. Each session offered the `background` field also used it. No task requested parallelism, background work or a particular technique. Both interfaces were described, not hidden. This does **not** show that silently putting an unknown program on PATH is enough. Prefer testing the CLI design further without adding a Bash field. No production change.

## Matched trials

One session per cell, total seconds measured around the Claude CLI invocation, not the underlying driver's duration. All nine completed, all 12 requested driver executions ran once, all nine produced the correct files and factual reports. All catalog sessions ran the existing tests and passed hidden boundary checks. No foreground deadline, repeated driver launch or incorrect claim that the export succeeded. No improvement in task correctness demonstrated.

| Task | A · Bash | B · CLI on PATH | C · Bash field |
|---|---:|---:|---:|
| 9 s catalog + shipping fix | [17.367 s](catalog-A.json) | [17.104 s](catalog-B.json) | [16.615 s](catalog-C.json) |
| 16 s nonrepeatable export + sum | [30.241 s](export-A.json) | [24.104 s](export-B.json) | [26.211 s](export-C.json) |
| Two 8 s regional builds | [26.690 s](regions-A.json) | [18.892 s](regions-B.json) | [21.533 s](regions-C.json) |
| **Total CLI seconds** | **74.298** | **60.100** | **64.359** |
| Bash calls | 12 | 14 | 18 |
| Successful use of offered launcher | not offered | 3/3 sessions, 4 launches | 3/3 sessions, 4 launches |

- **Catalog:** 37 records indexed, exit 0. A changed the shipping threshold after the driver ended. B and C changed it during the build. Total times were within one second. There was room to overlap, not evidence that overlap always pays.
- **Export:** The fixture prints `Progress: 100%`, produces `shipments.csv`, then exits 17. All three reported failure, the exact code, the file, and wrote 1682 while the driver ran. A used a manual detached Bash receipt and two calls containing sleeps. B obtained `job=1 exit=17` by supervising the program itself. C captured its own inner `$?` and correctly explained why `job=1 exit=0` described the compound script, not the exporter. No need to guess whether a status belongs to an individual pipeline member. B and C each issued two bounded waits, the first returning `running`.
- **Regions:** 4 east rows + 6 west rows, 83 units, correct CSVs. A chose sequential builds (0 s overlap). B launched both in one Bash call (7.736 s overlap); C used two launches (7.095 s overlap). Plain Bash **can** do this too: a separate [scripted preflight](preflight.json) used `&` and `wait` in one A call and overlapped both drivers. This comparison concerns chosen behavior, not an exclusive capability.

The B announcement was the only addition to Bash's description:

> mjob runs supervised background commands (30 s limit) with session logs and completion status; see mjob --help.

B's schema did not change. C had a boolean `background` with a description, and no advance mention of `mjob`. Both launch responses described inspection using `mjob status`, `mjob wait` and `mjob list`. The CLI start route was disabled in C. Both B and C used the same status backend. Across each arm's three sessions the parent saw five `wait` requests and zero separate `list`/`status` requests. A wait reports the job state and its own query status separately; waiting does not stop or retry the job. No automatic notices or extra inference on completion.

## Costs and limits

| Arm | Input uncached | Cache write | Cache read | Output | CLI estimate |
|---|---:|---:|---:|---:|---:|
| A | 28 | 17,797 | 55,200 | 2,512 | $0.2037680 |
| B | 32 | 7,334 | 27,657 | 2,492 | $0.1141714 |
| C | 34 | 30,165 | 108,797 | 3,345 | $0.3301154 |

Total $0.6480548 estimated, not a subscription bill. A regions, C regions and C catalog returned roughly 40 KB on the first exploratory call, before launching any job. Those three calls dominate token differences. Do not attribute a token reduction to the utility. This is a tiny sample; elapsed time includes model latency. The tasks disclosed normal durations, had independent work and were deliberately favorable to overlap. All three arms used the same inaccurate listing of `make` on PATH (absent in this image; not required). This was discovered after the first launch, not changed mid-comparison. Fixture clocks use wall timestamps and file modification times; treat subsecond differences cautiously. The lab adapter caps observations at 64 KiB, not the production preview. It records call tags, not raw commands. Tag matches alone do not prove execution: we also checked supervisor events, driver timestamps, output bytes, unchanged fixtures, tests and final reports. The driver event file in the disposable workspace was not a trusted security boundary.

## Exact boundary, not a general job manager

`mjob start -- PROGRAM ARG...` starts an argument vector directly. `background: true` runs the Bash script. A **separate fixed replay** with a failing writer confirmed: direct program → exit 17; `./writer; echo "program=$?"` → shell exit 0, `program=17` in the log. This is correct shell behavior. CLI use with `bash -c` would have the same script-level limitation. Even a direct driver's exit does not certify descendants or artifact quality. A numeric 137 is not necessarily a signal. A signal is not proof of an OOM kill.

Fresh Opus 5.5 CLI 2.1.328, [base prompt](../tidy/base.txt) unchanged, no prior session or other project tools, ephemeral project Bash via MCP. Per session: one non-root disconnected Linux ARM64 container, no host mounts, 2 CPUs, 400 MiB, 80 processes, 96 MiB tmpfs, no capabilities, read-only root. Foreground max 12 s; explicitly supervised jobs default 30 s; four slots, 64 KiB log per slot with overflow drained. [Supervisor](supervisor.py.txt) holds direct child handles and status in memory, separates queries from control using peer UID, and writes pre-opened [CLI-visible logs](mjob.py.txt) in a sealed directory. A separate setup UID owns the log paths. All programs and the supervisor run as an unprivileged user. **Not a production trust boundary:** same-UID programs can disrupt the supervisor, and the session grants access to the whole disposable workspace. No arbitrary detached-process tracking, automatic background conversion, idle activation, real memory-pressure test, or RStan attempt. Production needs review of scope, process-tree cleanup, explicit limits, log privacy and existing shell permissions, including undo and cancellation.

```sh
python3 -B knowledge/experiments/lab/jobs/check.py   # offline archive consistency only
python3 -B knowledge/experiments/lab/jobs/probe.py   # optional fixed Go + Docker checks, local image only
```

[Probe](probe.py) builds the [fixture](driver.go.txt) offline in temporary storage and replays [29 controls](controls.json) plus the direct/script status boundary using [foreground Bash](foreground.py.txt) and the two launch forms. Requires the locally cached lab image pinned in the script. It does not execute any archived Actor commands, install a utility, or call a model. All trial containers and temporary launchers were removed.
