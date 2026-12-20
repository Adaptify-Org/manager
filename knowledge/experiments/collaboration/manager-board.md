# Building a board feature using Manager's own board

Claude Code and Codex both received the same brief: contribute either the
implementation or the tests for `View.Focus` in Go. We supplied the interface
contract, the existing Go types, two labels, and asked for one public finding
naming the contribution. No assigned roles, mandatory reservations, separate
planning calls or scripted order. A maintainer reviewed both proposed files,
connected the MCP input and added integration and response-size checks.

## What the board recorded

The [eight events](manager-board-events.json) omit process IDs. Manager
created two overlapping claims on `board/focus`. Claude announced the
implementation without reserving it. Codex reserved `board/focus/tests` and
announced the tests. Manager removed the reservation when Codex exited. Both
findings remained. The returned files were distinct. The log does not prove
that Codex's choice was caused by Claude's note.

| Client | Input | Cache reads within input | Output | Contribution |
| --- | ---: | ---: | ---: | --- |
| Claude Code | 21,191 | 15,552 | 808 | [Filter](../../../internal/board/focus.go) |
| Codex | 73,906 | 68,179 | 894 | [Unit tests](../../../internal/board/focus_test.go) |

Elapsed to both proposals: 30.81 s, excluding review and integration. These
are native CLI measurements, not Manager billing data. No total USD figure
was available. One run with predefined choices isn't evidence of cost savings.

## What ran where

A disposable project ran two concurrent `manager run` tasks with the default
Freehand workflow, a shared project and workspace ID, and only `inbox` and
`board` granted. A temporary test adapter passed the generated instructions,
request and Manager-issued stdio MCP configuration to the native clients and
returned their text through the driver event protocol. **The adapter stood
in for Docker Agent**, not the board. Manager handled authorization, identity,
coordination, state, task results and cleanup. The native clients used their
own account settings outside the runtime. No native driver was installed.

## Offline verification

From the repository root, without a model call:

```sh
go test -race -count=1 ./internal/board ./runtime ./tests -run 'Focus|Board|Reservation'
go test -count=1 -v ./internal/board -run '^TestFocusedBoardResponse$'
```

On eight work areas with eight claims, eight reservations and 32 notes, the
full JSON snapshot was 6,089 bytes. Reading `api` returned 813 bytes and
excluded `api2`. This measures the board response alone, not the MCP wrapper,
any attached inbox messages, inference tokens or billing. A focused read
changes neither who can read the board nor what a watch delivers.
