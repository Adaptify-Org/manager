# Manager release plan

**Goal** · A developer can register a team from declarative files, run it
locally and trace each Process to its Actor. CortexOS can then use the
same definitions with its own supervisor.

## Local prototype

| Requirement | Observable result | Checks |
| --- | --- | --- |
| F1.1 | Resolve reusable Agentfiles and Compose includes. Validate the complete team before opening the registry. | [Composition tests](../tests/compose_test.go) |
| F1.2 | Save registrations across invocations. Reject invalid or stale edits. Preserve omitted records and existing history. | [Registry tests](../tests/lifecycle_test.go), [damaged state](../runtime/recovery_test.go) |
| F1.3 | Start at most one Process per Actor. Preserve snapshots and retry failed launches. Keep a reservation until the worker releases its lock. | [Concurrent starts and restart](../tests/lifecycle_test.go), [recovery](../runtime/recovery_test.go) |
| F1.4 | Restrict skill reads and local MCP calls to capabilities granted by the host, Agentfile, Role and applicable network. | [Grant checks](../tests/compose_test.go), [worker calls](../tests/lifecycle_test.go) |
| F1.5 | Run the [walkthrough](../README.md#try-it) offline. `manager up` and `manager compose up` read the same `compose.yaml` and reuse the same Processes. | [CLI integration](../tests/lifecycle_test.go), [home selection](../internal/cli/options_test.go) |

The [example team](../examples/team/compose.yaml) registers three Roles, three
Identities, three assignment pairs and three Actors. Reapplying it keeps
the same two live Process IDs. [Review mode](../examples/team/review.compose.yaml) adds
Alice's reviewer without changing who she represents.

## Next milestones

1. **CortexOS adapter.** Run one real review through the shared definitions.
   Map CortexOS Roles and per-run accounts to the Actor and Process IDs.
   Keep the existing CortexOS supervisor responsible for its workers.
2. **Portability and capacity.** Run the lifecycle tests against a second
   backend. Measure idle Actors, live Processes, start latency and recovery
   time separately. Record the hardware and storage configuration.
3. **Public release.** Confirm the public Go module path, test a clean build
   with public dependencies, and review the [license](../LICENSE) and
   [dependency notices](../packaging/THIRD_PARTY_NOTICES).

## Open decisions

How should authors customize a shared team when additive includes are
insufficient? When should one Actor support concurrent Processes? How
should a host handle revocation for a running model-backed agent?

Remote MCP services, credentials, automatic scaling, billing and task
routing are outside the local proof. Managed hosting and paid support
could use the same open-source definitions and runtime.

[Architecture](../README.md#architecture) · [Compose rules](../README.md#compose-a-team)
