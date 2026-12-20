# Save the definition, read current data

20 December 2026 · [Plan](plan.md) · [Task and tool](task.json) · [Source views](source.sql) · [Actor's temporary view](reply_queue.sql) · [Trial](result.json) · [Mechanical results](checks.json)

**A live view can solve data freshness without solving meaning.** The previous [help-desk export](../app-shell/README.md) stayed at nine tickets after a new public reply. Here an Actor defined a queue over three app-provided views, using the same [synthetic data](../app-shell/fixture.py). No copy of the queue rows was needed to keep the view current. The archive contains synthetic results for independent verification, not a serving cache.

## Observed

One fresh Opus 5.5 session, **SQL only**, 8 calls, 22.189 seconds, CLI estimate $0.08184. The app supplied names discoverable via SQLite's catalog, customer visibility rules, projected columns and the task's definition of “waiting.” The Actor chose the joins, filtered out internal notes before ranking messages, created one temporary view and reported 9 tickets, oldest T101. One call to `length` was denied by the lab function allowlist. One demonstration, not a comparison of SQL with Bash. The bounded answer stored in the record ends at 1,300 characters.

| State read by the test controller | Visible queue |
| --- | ---: |
| Original | 9 |
| Second connection committed public agent reply M097; reader still in its old transaction | 9 |
| New read transaction, identical definition | 8 |
| New connection, temporary view initially absent; reapply definition only | 8 |
| Remove C03 from the allowed set; read again | 7 |
| Add customer message M098 with the same time as M097, greater ID | 8 |
| Add a later internal note M099 | 8 |

Only the original view creation and initial report involved inference. Subsequent reads used `SELECT ticket_id, customer_name, last_public_at FROM reply_queue ORDER BY last_public_at,ticket_id`. The app wrote through a separate SQLite connection in WAL mode. The controller reconstructed `CREATE TEMP VIEW` from SQLite's catalog text for the new session. The reviewed definition also produced identical results in a second disposable run. A revoked grant does not retract already delivered material. The visibility test was a new read after a committed row change, not a test of revoking an in-flight transaction. Enforce current grants at the access boundary, including cached outputs, and end outstanding reads if required.

The disposable SQLite 3.54.1 reader used `mode=ro` on the main DB, a lab authorizer, bounded statements and a private temporary schema. All ten fixed negative controls returned errors (direct message, customer and allowed-set reads, view delete, table update, persistent and temporary table copies, attach, begin, multiple statements). Catalog metadata was visible. **Not a production access boundary.** Use application-approved data interfaces or database-enforced roles and row/column filtering in real deployments. Do not rely on arbitrary SQL, view names or a model for authorization. The non-root worker ran without networking or host mounts, with a read-only root, 8 MiB tmpfs, 128 MiB memory and one CPU. Temporary launchers and the database were removed; no live app was connected.

`python3 -B knowledge/experiments/lab/app-sql/check.py` compares all archived ordered rows with an independent Python calculation and verifies the recorded inputs and controls. It does not execute saved SQL, run a model or assert that every narrative statement is correct.

## The missing link (design sketch, not tested)

Who says an internal note doesn't count as a reply? In this test the requester did. In an organization that rule may come from a wiki revision, be limited to one team, or be disputed. A current query can still implement an obsolete rule. Keep the definition and its assumptions discoverable separately from the query results:

- **Current facts:** resolve authorized ticket IDs and messages at read time. Show the observation time or source revision when combining systems. A missing source is not an empty queue.
- **Working definition:** link the queue to the relevant source fields, its scope and a check for internal notes. Version the definition when what counts as a reply changes.
- **Evidence and exceptions:** link to a specific policy revision or an attributed, shareable human clarification. Keep an unconfirmed lead distinct from a rule. Mark dependent definitions for review if that evidence changes; never let a wiki page confer permissions.

This extends the [Lazy Swarm distinction between a lead and a verified finding](../../../decisions/lazy-swarm.md#who-maintains-shared-understanding). It does not require each Actor to reconstruct a company-wide model, nor does the SQL experiment establish cross-source identity or policy interpretation.
