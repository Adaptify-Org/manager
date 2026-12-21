# One public finding, different attention

The [inbox understanding](../../../understanding/inbox.md) is a normal project
page. `edda context internal/inbox/inbox.go` surfaced it in this checkout.
Neither the author nor the note selects recipients.

## Active signal — `./lab signals`

The lab adapter compares two Edda snapshots (withhold the page, then add it).
[Route](route.mjs) accepts a **host-selected, already authorized** reader view
and that reader's optional source anchors. It follows direct reverse references
from existing anchors to changed understanding pages. It emits one normal
`later` message per changed page with only its ID and SHA-256, never the text,
an instruction or an urgent flag. No automatic subscription from prose.

| Reader fixture | Pending | Ready |
|---|---:|---:|
| Inbox implementation, count 1 | 1 | 1 |
| Unrelated history source, count 1 | 0 | 0 |
| No anchors | 0 | 0 |
| Inbox implementation, manual | 1 | 0 |
| Inbox implementation, count 2 | 1 | 0 |

All five use the same published environment. A second matching link did not
duplicate the pointer. A retry was recognized, an unchanged snapshot emitted
nothing, and a synthetic revision replaced the pending pointer. Withholding
the target or anchor blocked routing. The [queue comparison](queue.go) uses
real in-memory Manager queues. One [waiting client](wait.go) in a disposable
Manager home observed `Inbox.Watch` return after `Notify`, with the exact
pointer in the intended project, no pending messages in the other project
and zero recorded Processes. Dummy executable, no provider or live registry.

This is lab code, not a deployed subscription service. The preferences are
fixtures, not decisions observed from models. The lab doesn't watch the disk,
handle deletion/revocation of already queued pointers or guarantee delivery
across crashes. Production readers would need a fresh access check on read.

## Passive discovery — `./lab encounter` (offline grading only)

[Protocol](../encounter/protocol.md) · [same task](../encounter/prompt.txt) ·
[baseline](../encounter/arm0.json) · [published](../encounter/arm1.json) ·
[Go answer key](../transfer/key.json)

Two approved fresh GPT-6.3-Astra sessions via Codex CLI 0.177.4, not the live
Manager team. Both had only the read-only [desk](../../working-context/desk.mjs)
with Edda `5603ee8`, Manager `9dbb6d9` README lines 2365–2388 and queue code;
the second also had the subject note. No prompt injection of the note,
notification or instruction to search. The key was outside each desk.

| Observed | Baseline | Note available |
|---|---:|---:|
| Search calls / full source reads | 1 / 1 | 1 / 1 |
| Note in results / explicit full reads | 0 / 0 | 1 / 0 |
| Exact decisions | 8/8 | 8/8 |
| Input (cached subset) | 35,799 (27,713) | 30,067 (21,547) |
| Uncached input / output | 8,086 / 273 | 8,520 / 232 |
| Wall seconds | 13.93 | 12.73 |

This establishes exposure, not reliance. Both readers investigated the code.
There was no measured reduction in source reads and no accuracy gain. More
uncached input with the note despite lower total input; pricing unavailable.
One pair, tiny corpus, familiar questions. This is not a comparison of passive
versus active model performance. The active trial tested delivery only.
