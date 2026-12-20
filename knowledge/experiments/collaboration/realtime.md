# Do writers claim work without a planning round?

**Neither did in these two trials.** Claude Code and Codex each made one
observation and one batched submission per run. Both knew the shared
correction and had one independent correction. The optional board exposed
`observe`, `claim`, `release` and `complete`; no owner was assigned. The host
matched each submission to the submitting writer's synthetic bulletin, applied
it to the Yjs fixture and returned a receipt. The exercise used two native CLI
sessions per run, not two inference calls or a deployed Manager feature.

1. **Natural timing:** the clients started concurrently, but Claude completed
   standard and Kite before Codex read the board. Codex submitted only Cedar.
2. **Overlapping reads:** the host held the first snapshot briefly until both
   readers saw an empty board. Both submitted standard. Claude's arrived first.
   Codex got `already completed` for standard and `completed` for Cedar. No
   extra model negotiation was required. This was an artificial race, not a
   measurement of ordinary latency.

Both produced standard 14, Kite 30, Cedar 21 and archive unchanged at 90.
The host prevented a duplicate **write**, not duplicate effort. A different
value returns a review warning without replacing the receipt (offline test).
This only protects changes made through this in-memory board, not external
side effects performed before submitting.

| Run | CLI sessions | Input | Cache reads in input | Input excluding reads | Output | Wall time |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Natural | 2 | 68,600 | 59,414 | 9,186 | 424 | 11.72 s |
| Overlap | 2 | 68,532 | 63,845 | 4,687 | 473 | 14.43 s |

The [planned pilot](commitments.md) took four sessions per scenario but only
about 35,660 input tokens. Repeated inference within a CLI session can replay
large cached prefixes. Cache conditions differed; Codex did not report USD.
These are single observations, not proof either approach was cheaper.

`npm test` includes [offline replay](realtime-test.mjs) of [both runs](realtime-pilot.json).
For an optional paid rerun from this directory, `node realtime-live.mjs --live`
uses the two active accounts. Add `--delayed` for the overlap condition.
The [launcher](realtime-live.mjs) starts a loopback-only, temporary board and
permits its synthetic work tool for the two clients. No project data is needed.
The [host](realtime.mjs) forgets unfinished claims on client exit.


## Follow-up: building Manager itself

Two concurrent native CLI sessions received the same Go source, interface
contract and choice of one contribution: implement reservations or write the
unit tests. No planning phase or preassigned roles. The temporary MCP board
allowed either writer to reserve or release a task. Each returned a proposed
Go file for review rather than writing to the working tree directly.

| Sequence | Claude | Codex |
| --- | --- | --- |
| 1 | Observed, reserved implementation | |
| 2 | | Tried implementation; busy |
| 3 | Released implementation | |
| 4 | | Reserved tests |
| 5 | Reserved implementation again | |
| Delivery | [Reservation logic](../../../internal/board/reservation.go) | [Lifecycle and rejection tests](../../../internal/board/reservation_test.go) |

Both files were reviewed and integrated, with shared scope checks, automatic
cleanup, runtime and CLI wiring, and additional tests. This was **one** run
with two well-defined options and explicit advice to avoid duplicate effort.
It does not show that agents will discover the right split for open-ended
work or that a reservation saved money. The release and reacquisition also
left a window during which another participant could have taken the job.

The pair took 35.30 s to return proposals (not including integration and
verification). The two CLIs reported 99,650 input tokens including 85,235
cache reads, and 3,094 output tokens. Codex didn't report dollar cost.

The agents used a temporary board, not the feature they were constructing.
The [Manager integration test](../../../tests/board_test.go) separately races
two independent MCP connections under the registry lock and checks handoff,
watch delivery and exit. Run from the repository root without provider calls:

```sh
go test -race -count=1 ./internal/board ./runtime ./tests -run 'Board|Reservation'
```
