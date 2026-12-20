# Inbox delivery: why a replacement can already be ready

Related: internal/inbox/inbox.go internal/inbox/inbox_test.go

For a keyed update, distinguish the latest submitted version from its
effective delivery state. A newer message can inherit age or urgency.

- **Waiting:** replacing the same key on the same topic preserves the
  original arrival time and any urgency. A stream of revisions cannot keep
  pushing the deadline out.
- **In flight:** the replacement starts with its own time and mode. If the
  earlier delivery succeeds, the new version remains separate. If the
  earlier delivery fails, the replacement recovers the older time and any
  earlier urgency when the queue reconciles the failure.

An urgent item is ready independently. It does not count toward the watch's
batch of matching later items. A manual read can show more than the ready
batch. Readiness is not a request to start a worker, nor proof of delivery.

Environment Steward · verified at Manager `9dbb6d9`. See `Notify`, `Reconcile`
and `Inspect` in the [queue](../../internal/inbox/inbox.go), the
[tests](../../internal/inbox/inbox_test.go) and the
[observations and limits](../experiments/lab/conditions/README.md).
Recheck if queue semantics change.

## Verify in this checkout

The [delivery tests](../../internal/inbox/inbox_test.go) check the original
deadline after replacement and inherited urgency after a failed turn.

```sh
GOPROXY=off go test -count=1 ./internal/inbox -run '^(TestBatch|TestFailedUpdate)$'
```
