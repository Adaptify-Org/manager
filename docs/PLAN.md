# Manager release plan

**Goal** · Anyone can install one executable, run a team from declarative
files and trace each Process to its Actor. Only contributors need Go.

## Day-one installation

The first public release includes a prebuilt `manager` executable.
The [installation guide](../README.md#install) is the default starting
point. The CLI and its workers run from the same binary.

1. **Package each target.** Build versioned archives for macOS and Linux
   on ARM64 and x86-64. Include a working example, installation instructions,
   the [license](../LICENSE) and [third-party notices](../packaging/THIRD_PARTY_NOTICES).
   Generate a SHA-256 checksum for each archive.
2. **Test the download experience.** On each target, verify the checksum,
   extract the package and install it without administrator privileges.
   With no Go, Docker, source checkout or model key, confirm `manager --version`
   reports the release version. Run `plan`, `up` twice, `ps` and `down`
   on the bundled example. The two Process IDs must survive the second
   start. All three Actors must remain registered and idle after shutdown.
3. **Check upgrades.** Replace only the executable after stopping the team.
   Confirm that registrations and history survive. Document how to remove
   the executable while keeping the state directory.
4. **Publish the verified packages.** Confirm the public repository and module
   path, set up release signing and macOS notarization, then publish the
   archives and checksums for the same tag. Link the downloads from the README.

Local preview packages are available through `make package`. The
[installation test](../tests/installation_test.go) checks the host package.
Cross-compilation alone leaves execution on each target to be verified.

## Local prototype

| Requirement | Observable result | Checks |
| --- | --- | --- |
| F1.1 | Resolve reusable Agentfiles and Compose includes. Validate the complete team before opening the registry. | [Composition tests](../tests/compose_test.go) |
| F1.2 | Save registrations across invocations. Reject invalid or stale edits. Preserve omitted records and existing history. | [Registry tests](../tests/lifecycle_test.go), [damaged state](../runtime/recovery_test.go) |
| F1.3 | Start at most one Process per Actor. Preserve snapshots and retry failed launches. Keep a reservation until the worker releases its lock. | [Concurrent starts and restart](../tests/lifecycle_test.go), [recovery](../runtime/recovery_test.go) |
| F1.4 | Restrict skill reads and local MCP calls to capabilities granted by the host, Agentfile, Role and applicable network. | [Grant checks](../tests/compose_test.go), [worker calls](../tests/lifecycle_test.go) |
| F1.5 | Run the [walkthrough](../README.md#try-it) offline. Repeating `manager up` reuses the same Processes. Starting through the Compose subcommand is rejected before registration. | [CLI integration](../tests/lifecycle_test.go), [home selection](../internal/cli/options_test.go) |
| F1.6 | Verify the archive checksum, install one executable and run the example without Go. Checking the version leaves project state untouched. | [Standalone installation](../tests/installation_test.go) |

The [example team](../examples/team/compose.yaml) registers three Roles, three
Identities, three assignment pairs and three Actors. Reapplying it keeps
the same two live Process IDs. [Review mode](../examples/team/review.compose.yaml) adds
Alice's reviewer without changing who she represents.

## Project commands

[Edda iteration 1](../spec/iterations/0001.md) defines selection, preview,
lifecycle control and inspection. The [requirements](../spec/sections/R3/)
link to Go code through `Satisfies` and to tests through `Verifies`.

| Requirement | Observable result | Checks |
| --- | --- | --- |
| F2.1 | Select defaults or explicit names in order, ignore duplicates and reject unknown targets before registration. File and project flags preserve message text. | [Selection model](../tests/selection_model_test.go), [options](../internal/cli/options_test.go), [CLI](../tests/project_test.go) |
| F2.2 | Separate same-named folders, share an explicit project across folders and reach old workers with `--legacy`. Reject an empty selector or shared state directory. | [Projects](../tests/project_test.go), [home and flags](../internal/cli/options_test.go) |
| F2.3 | Preview registrations, access and selected starts without creating files. Show pending restarts, blocked changes and released leases without writing recovery records. | [Preview](../tests/project_test.go), [recovery](../runtime/recovery_test.go) |
| F2.4 | Replace one Process with the saved brief. Preserve other IDs and history. Repeated shutdown is safe. Foreground cleanup releases only workers that invocation started. | [Lifecycle](../tests/project_test.go), [ownership](../tests/lifecycle_test.go) |
| F2.5 | Include live and idle Actors in the table and JSON. Resource lists and individual inspection agree. | [Status and inspection](../tests/project_test.go) |
| F2.6 | Report a start, a stop and the replacement start once each. Actor filtering excludes other runs. Messages and tool arguments stay private. | [Lifecycle streams](../tests/project_test.go) |

Run `make test` with Go. With the optional pinned Edda checkout, `make verify`
also checks the spec and builds a report from this run's Go test results.
The [five acceptance examples](../spec/ac/) link to those tests. A future
adapter can run the contracts against an independent model.

## After the first release

1. **CortexOS adapter.** Run one real review through the shared definitions.
   Map CortexOS Roles and per-run accounts to the Actor and Process IDs.
   Keep the existing CortexOS supervisor responsible for its workers.
2. **Portability and capacity.** Run the lifecycle tests against a second
   backend. Measure idle Actors, live Processes, start latency and recovery
   time separately. Record the hardware and storage configuration.

## Open decisions

How should authors customize a shared team when additive includes are
insufficient? When should one Actor support concurrent Processes? How
should a host handle revocation for a running model-backed agent?

Remote MCP services, credentials, automatic scaling, billing and task
routing are outside the local proof. Managed hosting and paid support
could use the same open-source definitions and runtime.

[Architecture](../README.md#architecture) · [Compose rules](../README.md#compose-a-team)
