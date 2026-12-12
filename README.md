# Agent Runtime

**Register and run AI agents from one Compose file, without writing code.**

The **agent registry** keeps track of who your agents are and which roles
they can fill. The **process runtime** starts, monitors and stops their
processes. Your agents stay registered even when every process has stopped.

**Compose** is the declarative layer over both. You describe the team
and choose which agents to start. Compose applies that definition to the
registry and asks the runtime to start the selected agents.

[Example](#one-team-three-agents-two-running) · [Architecture](#architecture) · [Roadmap](#roadmap) · [License](#license)

## One team, three agents, two running

The [example Compose file](team.compose.yaml) shows how the proposed
system works. Alice can develop and review code. Bob can review.
Each named agent is an **Actor**. Each execution is a **Process**.

| Registered Actor | Identity | Role | Process |
| --- | --- | --- | --- |
| `alice-dev` | Alice | Developer | Running |
| `alice-review` | Alice | Reviewer | None |
| `bob-review` | Bob | Reviewer | Running |

To have Alice review a change too, add `alice-review` to the start list
and apply the file again. The runtime starts one new Process. The other
two keep running.

The registry also holds Charlie, who has no role yet, and an Auditor role
that nobody holds. You can define either one first and connect them later.

## Architecture

Compose and applications use the same API to register agents and run them.

```text
[Compose] ----- applies a team ---+
                                  +--> [Runtime API]
[Application] -- requests a run --+          |
                                             +-- saves Actors --> [Registry]
                                             |
                                             +-- runs Actors ---> [Runtime]
```

### The agent layer

An **Identity** names who an agent represents. A **Role** describes its
responsibilities and allowed tools. An **assignment** connects the two.
One Identity can hold several Roles, and several Identities can share a Role.

An **Actor** is a named agent you can start. In the proposed design, it
selects one Identity, one assigned Role and a driver that knows how to run it.

Looking up the Reviewer Role finds Alice and Bob. Looking up Alice finds
both her Actors. The application decides who gets the work.

### The runtime layer

A **Process** is one execution of an Actor. It has a unique ID, an access
account and a record of the definition it started with. Restarting
`alice-dev` creates a new Process. Both runs remain visible in that
Actor's history.

The first version would allow one live Process per Actor. Two clients
starting the same Actor get the same Process. Alice's two Actors can
still run at the same time.

### What happens when you apply the file again

| Situation | Expected behavior |
| --- | --- |
| Nothing changed | Keep the current definitions and running Processes. |
| Bob's Actor names a Role he lacks | Reject the invalid definition before changing the team. |
| A Role's brief changed | Use the new brief on the next start. |
| An entry is omitted | Keep the registered record. Deletion requires an explicit request. |
| One start failed | Keep the other Processes running. Retry the failed start on the next apply. |
| The host restarted | Reconnect to surviving Processes. If a Process might still be running, block a duplicate start until its state is known. |

The registry validates all assignments before saving a revision. It
rejects stale edits. The runtime reserves a Process ID before launch so
the supervisor can find that execution after a crash.

The host controls available drivers, tools and credentials. A team file
cannot grant itself additional access.

### Standalone and embedded use

The proposed design uses a small Go library with a local command line.
Each host supplies storage and a supervisor that manages Processes.
One host owns each registry.

**CortexOS** is the proposed first application. It can embed the library,
reuse its Role store and supervisor, and link each run to an Actor while
keeping separate access accounts. CortexOS decides who gets a task and
when to request a review.

The standalone host runs without CortexOS. Both hosts must pass the same
lifecycle checks.

## Local walkthrough

The first demonstration will use a local echo worker that responds to
a message without a model key, a hosted account or a network connection.

1. Apply the original example twice. Expect three Actors and the same two live Process IDs.
2. Inspect `alice-review`. It should be registered with no live Process.
3. Stop and start `alice-dev`. It should get a fresh Process ID while Bob's stays the same.
4. Reopen the runtime. Check that Alice's history shows both runs and that the live worker responds.
5. Change Bob's Actor to use the Developer Role without assigning it to Bob. The runtime should reject the change and leave both workers running.

## Roadmap

1. **Registry and Compose.** Validate team definitions and preserve registrations across restarts.
2. **Local execution.** Complete the walkthrough with the echo worker.
3. **CortexOS integration.** Run one review through the shared API and trace it back to its Actor.
4. **Portability and scale.** Repeat the lifecycle checks on a second backend. Measure idle Actor capacity, concurrent Processes, startup time and recovery time separately.

Two questions remain open for later versions. When should one Actor run
several Processes at once? What should happen to a live Process when
its Role assignment is revoked?

Before a public release, verify that a clean build needs no private
CortexOS dependencies. Review distribution rights for reused code and
include the license and any required third-party notices.

## What stays open

The open-source project covers the registry, runtime, Compose format,
command line and local execution backend. Paid support and managed hosting
could use the same team file and API.

## License

Agent Runtime, including its documentation and examples, is licensed under
the [Apache License, Version 2.0](LICENSE).
