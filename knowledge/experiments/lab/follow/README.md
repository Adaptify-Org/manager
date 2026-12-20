# Did one Actor leave an interest for its next visit?

**No.** One fresh GPT-6.3-Astra session answered the [incident](task.txt)
without a `follow` call. The [predeclared stop](protocol.md) applied: no
publication on behalf of the reader, no inferred watch, no later model
sessions. This is not a test of whether a later signal improved a decision.

The [role](role.txt) gave ongoing inbox responsibility. [Tools](desk.mjs)
allowed searching approved Edda records, reading pages, inspecting impact,
and optionally publishing a project question tied to one allowed source.
A local control accepted one valid follow and rejected a second, unknown
sources and reading outside the snapshot. No live Manager registration.
The isolated Codex CLI 0.177.4 session had no shell or web tools. Its desk
had Manager 9dbb6d9 README lines 2347–2398, queue code and the existing
[inbox page](../../../understanding/inbox.md), not the later retry finding.

[Saved metadata](initial.json): two MCP discovery calls and one desk `find`;
no known record ID in that result. The query and raw answer were not kept;
absence of IDs doesn't distinguish an empty search from malformed input or
another tool issue. No basis to claim lack of interest, correct advice,
awareness of the tool or a deliberate refusal. 11.77 seconds, 20,711 input
(18,484 cached), 263 output tokens. No dollar price available.

## Offline follow-up

`./lab follow` rebuilds [the incident](incident.go.txt) and [boundary probe](decisions.go.txt)
from pinned sources with local Go, Git and Python 3, then checks Edda routing
and lookup. No provider calls. No durable monitor. [Eight observations](boundary.txt)
show why retrying a previously acknowledged message is not permanent
idempotency. The Steward published [a passive finding](../../../understanding/inbox-retries.md)
after the session. Replaying publication with the actual empty watch list
emits no pointer; a separate synthetic watch of the implementation emits one.

[Eight diagnostic terms](terms.json) returned at least one result in 4/8
cases before publication and 8/8 after. The note covered `deduplication`,
`idempotency`, `duplicate` and `permanent deduplication` without losing any
prior source hits. The writer knew the terms; this is a targeted vocabulary
repair, not independent retrieval performance or a replay of the Actor's query.
