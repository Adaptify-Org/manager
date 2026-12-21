# Board recovery: what a watch actually replays

Related: internal/board/board.go internal/board/board_test.go internal/board/focus.go internal/board/focus_test.go

A snapshot is not an acknowledgment. `Inspect` returns a copy via
[Focus](../../internal/board/focus.go), even for `.`: editing a returned
claim, reservation or note does not edit the live board. Changing the watch
scope resets its cursor to the current sequence; repeating the same watch
preserves the backlog. A one-time focus doesn't change the subscription.

[Replay](../../internal/board/board.go) filters by Actor, not process or
runner. It advances across skipped events, including the reader's own and
unrelated scopes. A refused send stops advancement at that event. A retry
can duplicate work if the receiver already acted. A slow retry can also
lose the event: only 128 changes survive. A cursor behind that window gets
a `refresh` first, then eligible retained events if the refresh is accepted.
Refresh is a reason to reconcile a current snapshot, not evidence that the
lost events were processed. No exactly-once or eventual delivery guarantee.

Environment Steward · Manager `9dbb6d9` · independently reviewed with Opus 5.5.
[Executable checks](../experiments/lab/morning/fresh.go.txt) ·
[scenarios](../experiments/lab/morning/fresh.txt). Recheck on implementation change.

## Verify in this checkout

A refused send preserves the pending event. An overflow produces a refresh.
The [snapshot test](../../internal/board/focus_test.go) checks storage isolation;
the [replay test](../../internal/board/board_test.go) checks the cursor.

```sh
GOPROXY=off go test -count=1 ./internal/board -run '^(TestBoardReplay|TestViewFocusSnapshot)$'
```
