# Existing Unix job control before a custom launcher

Follow-up to the [discovery trials](README.md). Those trials tested the discoverability of a described CLI, **not** whether a new utility is necessary. No new Opus calls or installations in this comparison.

- **Bash:** `&`, `$!`, `jobs`, `wait` already cover parallel work in a single call. Across fresh noninteractive Bash processes the second shell had an empty job table and `wait` on the first shell's still-running child returned 127, “not a child of this shell”. `nohup` does not transfer parenthood. [Manager starts a fresh shell per call](../../../../internal/direct/local.go).
- **[Task Spooler](https://viric.name/soft/ts/):** closest existing CLI. `ts` with [Homebrew](https://formulae.brew.sh/formula/task-spooler), [`tsp` on Debian](https://manpages.debian.org/trixie/task-spooler/tsp.1.en.html). Neither installed here. v1.0.4 source archive verified against the Homebrew formula SHA-256 `b1ab3db52dca36af3699178b8d0e936a30107f8d5c86a974163c580823b01790`, built in a non-root offline Linux amd64 temp container (`sha256:93461db3cec697c31585941a3b9387c1398495aa1ff0aee2ac752c7230b50ef8`). No host mount or install. With `TS_SLOTS=2`, two two-second jobs ran in 2.19 s combined; `ts -l` showed both running; a different `TS_SOCKET` showed an empty queue. Separate shells retrieved results with `ts -w ID`, `ts -i ID` and `cat "$(ts -o ID)"`. A job printing `100%` then exiting 17 was reported correctly. The private socket selects a queue, not a same-user security boundary. Set socket and temp directory consistently across calls, not just in one shell.
- **[tmux](https://man.openbsd.org/tmux.1):** installed 3.8 on this Mac, absent in the Alpine lab. Confirmed using `-S` with a disposable private server and no personal configuration. Set `remain-on-exit on` before starting jobs. Multi-argument launches and `list-panes -a -F '#{window_name} done=#{pane_dead} status=#{pane_dead_status} signal=#{pane_dead_signal}'` distinguished numeric exit 137 and SIGKILL. A terminal is useful for interactive work, not byte-exact capture of noninteractive streams.

| Direct child | Task Spooler `-w` shell status | Task Spooler `-i` | tmux dead pane |
|---|---:|---|---|
| `exit 0` | 0 | exit 0 | status 0 |
| `exit 17` | 17 | exit 17 | status 17 |
| `exit 137` | 137 | exit **-119** | status 137 |
| SIGKILL | 255 | killed by signal 9 | signal `kill` |
| `timeout -s KILL 1 sleep 5` | 255 | killed by signal 9 | not tested |

Task Spooler v1.0.4 `execute.c` stores `WEXITSTATUS` through `signed char`; for a high normal exit check the wait status too. A signal alone doesn't establish a deadline. Its `-K` stops the queue server, not already running commands; private job output files remained after shutdown. Session lifetime, bounded storage and cleanup still matter. Prefer comparing an isolated stock Task Spooler queue with the lab CLI before writing new scheduling code. Nothing changed in the harness.
