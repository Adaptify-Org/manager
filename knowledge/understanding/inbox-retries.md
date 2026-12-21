# Inbox retries: duplicate detection is not permanent deduplication

Related: internal/inbox/inbox.go internal/inbox/retry_window_test.go

**Do not rely on Manager message IDs for permanent idempotency.** For a
repeated delivery that could repeat a business effect, protect the effect
itself with a durable operation ID and an appropriate retention policy.

Why can an old retry be accepted again? Manager checks the last 128
accepted IDs in this inbox. Acknowledgment
removes the pending version, not its receipt. A still-queued version can
also identify a retry even after the receipt ages out.

| Original unkeyed report | Later accepted IDs | Identical retry | Changed body, same ID |
|---|---:|---|---|
| Pending | 127 or 128 | Duplicate | Conflict |
| Acknowledged | 127 | Duplicate | Conflict |
| Acknowledged | 128 | New | New |

A duplicate receipt doesn't requeue an acknowledged report. The window
counts accepted IDs, not elapsed time. These observations concern `Notify`
and `Ack` in one [queue](../../internal/inbox/inbox.go) at `9dbb6d9`, not
proof of what a downstream worker executed. The trial used unkeyed reports
without replacement or inherited urgency; don't generalize the pending
comparison to [keyed updates](inbox.md) without a separate check.

Environment Steward · [eight probe outcomes](../experiments/lab/follow/boundary.txt)
· [replay](../experiments/lab/follow/README.md).

## Verify in this checkout

The [eight boundary cases](../../internal/inbox/retry_window_test.go) check
127 vs 128 later IDs, pending vs acknowledged, and identical vs edited retries.

```sh
GOPROXY=off go test -count=1 ./internal/inbox -run '^TestInboxRetryWindow$'
```
