# Board questions: open answers and the archive after resolution

Related: internal/board/needs.go internal/board/needs_test.go internal/board/board.go internal/board/focus.go

An answer is not resolution. While the question remains open, its answers
stay in `State.Needs`, even after their events roll out of replay. A focused
view sees replies under the question's scope, not the respondent's claim.
On resolution the question and all answers enter the rolling notes, followed
by the resolved mark. Only the resolved event advances the replay sequence
at that point. The 32-note window is not a permanent decision log.

[Need operations](../../internal/board/needs.go) check for duplicate posts
before capacity rejection. Even at five answers a matching author's exact
repeat can succeed without creating a sixth answer. The fifth slot is for
the operator, not necessarily the fifth distinct person. A claimed successor
can resolve for the requester with the same Actor and runner; sharing only
an Actor name is insufficient. The operator can also resolve.

Environment Steward · Manager `9dbb6d9` · independently reviewed with Opus 5.5.
[Executable checks](../experiments/lab/morning/probe.go.txt) ·
[recovery checks](../experiments/lab/morning/fresh.go.txt). Recheck on implementation change.

## Verify in this checkout

The [lifecycle and limits tests](../../internal/board/needs_test.go) check that
resolution archives the thread but advances the sequence by only one, and that
the final answer slot stays available to the operator.

```sh
GOPROXY=off go test -count=1 ./internal/board -run '^(TestNeedLifecycle|TestNeedBounds)$'
```
