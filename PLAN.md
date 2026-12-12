# First release plan

**Goal** · A developer can run [one team file](team.compose.yaml) locally,
restart an Actor and trace both Processes back to it. CortexOS can then
use the same API without taking on a second process supervisor.

This draft covers the first local proof and the path to adoption.
The commands below describe a proposed interface.

## Milestones

| Order | Deliverable | Evidence to move on |
| --- | --- | --- |
| 1 | Define the Compose format and durable registry. | Applying the example twice produces the same records. Invalid references leave the registry unchanged. |
| 2 | Run the bundled echo worker on one machine. | The local walkthrough passes without a network connection or model key. |
| 3 | Connect one CortexOS reviewer through an adapter. | A real review appears once in CortexOS. Its Actor links to the run, which keeps its own access account. |
| 4 | Test portability and capacity. | A second backend passes the same lifecycle checks. Publish measurements for idle Actors, concurrent Processes, start latency and recovery on the tested hardware. |

## Local walkthrough

Start with an empty registry. The echo worker stays alive until stopped
and echoes a test message so the check can verify it is responding.

1. Run `runtime compose up team.compose.yaml` twice. Expect 3 Roles,
   3 Identities, 3 assignment pairs, 3 Actors and 2 live Processes.
   The second call preserves both Process IDs.
2. Run `runtime inspect alice-review`. Expect a registered Actor with
   no Process. Charlie has no assignment and nobody holds the Auditor Role.
3. Run `runtime stop alice-dev`, then `runtime start alice-dev`.
   Expect a new Process ID. Bob's Process keeps its original ID.
4. Reopen the runtime. Run `runtime history alice-dev`. Expect 1 stopped
   Process and 1 live Process under the original Actor. Verify the live
   worker answers and that recovery created no extra Process.
5. In a copy of the file, change Bob's Actor to use the Developer Role.
   Apply that copy. Expect an error naming the missing assignment. Both
   live Processes and the registered team stay unchanged.

## Release boundary

Keep the first proof local. Leave task routing, automatic scaling, billing
and multi-host scheduling for separate product decisions.

Before a public release, confirm the project name and build from a clean
checkout without any private CortexOS dependency. Review distribution
rights for reused code and dependencies. Include the [Apache 2.0 license](LICENSE)
and any required third-party notices in the release.

[Intent](README.md) · [Architecture and open decisions](architecture.html)
