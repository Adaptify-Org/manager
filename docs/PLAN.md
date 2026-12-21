# Manager release plan

**Goal** · Anyone can install one executable, run a team from declarative
files and trace each Process to its Actor. Only contributors need Go.

## Day-one installation

The first public release includes a prebuilt `manager` executable.
The [installation guide](reference.md#install) is the default starting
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
3. **Check upgrades.** Test compatible upgrades after stopping the team.
   For direct-driver registries, follow the [migration guide](reference.md#moving-an-existing-team-to-docker-agent).
   Preserve the old state and test the new team independently. Document how to remove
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
| F1.3 | Reserve a separate lease for each occupied slot. Preserve snapshots and retry failed launches. Keep a reservation until the worker releases its lock. | [Concurrent starts and restart](../tests/lifecycle_test.go), [recovery](../runtime/recovery_test.go) |
| F1.4 | Restrict skill reads and local MCP calls to capabilities granted by the host, Agentfile, Role and applicable network. | [Grant checks](../tests/compose_test.go), [worker calls](../tests/lifecycle_test.go) |
| F1.5 | Run the [walkthrough](reference.md#try-it) offline. Repeating `manager up` reuses the same Processes. Starting through the Compose subcommand is rejected before registration. | [CLI integration](../tests/lifecycle_test.go), [home selection](../internal/cli/options_test.go) |
| F1.6 | Verify the archive checksum, install one executable and run the example without Go. Checking the version leaves project state untouched. | [Standalone installation](../tests/installation_test.go) |

The [example team](../examples/team/compose.yaml) registers three Roles, three
Identities, three assignment pairs and three Actors. Reapplying it keeps
the same two live Process IDs. [Review mode](../examples/team/review.compose.yaml) adds
Alice's reviewer without changing who she represents.

## Project commands

[Edda iteration 1](../knowledge/spec/iterations/0001.md) defines selection, preview,
lifecycle control and inspection. The [requirements](../knowledge/spec/sections/R3/)
link to Go code through `Satisfies` and to tests through `Verifies`.

| Requirement | Observable result | Checks |
| --- | --- | --- |
| F2.1 | Select defaults or explicit names in order, ignore duplicates and reject unknown targets before registration. File and project flags preserve message text. | [Selection model](../tests/selection_model_test.go), [options](../internal/cli/options_test.go), [CLI](../tests/project_test.go) |
| F2.2 | Separate same-named folders, share an explicit project across folders and reach old workers with `--legacy`. Reject an empty selector or shared state directory. | [Projects](../tests/project_test.go), [home and flags](../internal/cli/options_test.go) |
| F2.3 | Preview registrations, access and selected starts without creating files. Show pending restarts, blocked changes and released leases without writing recovery records. | [Preview](../tests/project_test.go), [recovery](../runtime/recovery_test.go) |
| F2.4 | Replace one Process with the saved brief. Preserve other IDs and history. Repeated shutdown is safe. Foreground cleanup releases only workers that invocation started. | [Lifecycle](../tests/project_test.go), [ownership](../tests/lifecycle_test.go) |
| F2.5 | Include live and idle Actors in the table and JSON. Resource lists and individual inspection agree. | [Status and inspection](../tests/project_test.go) |
| F2.6 | Report a start, a stop and the replacement start once each. Actor filtering excludes other runs. Messages and tool arguments stay private. | [Lifecycle streams](../tests/project_test.go) |
| F2.7, S2.7.1 | List Actors across the home. Separate Agent state from task activity. Show matching Process IDs, active sessions and the latest task even after a supervisor restart. | [Project scope](../tests/project_test.go), [lifetime](../tests/resident_test.go), [parallel tasks](../tests/concurrency_test.go) |
| F2.8 | Rank Actor usage and trace measured tokens, cost estimates, tool calls and context sizes to a run. Keep unreported values unknown. | [Usage reports](../tests/stats_test.go), [delegation](../tests/messages_test.go), [MCP](../tests/client_test.go) |
| F2.9 | Resolve a request or Process ID to a project-local tree. Count each recorded child once and reject ambiguous matches. | [Trace tests](../internal/usage/trace_test.go), [project selection](../tests/stats_test.go) |
| F2.10 | Group filtered work by originating request, Actor, session, model or profile and measure repeated context without logging it. | [Grouping](../internal/usage/trace_test.go), [conversations](../tests/session_test.go) |
| F2.11 | Monitor private registries for abandoned Processes across projects. Keep workers running when the daemon stops. | [Daemon tests](../tests/daemon_test.go) |
| F2.12 | Archive a project with no active Processes or sessions by exact name or registry ID. Preserve history and show new activity automatically. | [Archive tests](../tests/status_test.go) |
| F2.13 | Label a project without moving its registry or changing its existing key. | [Display names](../tests/operator_test.go) |
| F2.14 | Check capacity, budgets and the bound engine on visible agents without submitting work. | [Readiness](../tests/operator_test.go), [profiles](../tests/connections_test.go), [limits](../tests/limits_test.go) |
| F2.15 | Inspect an agent by name or project, including its purpose, effective grants, connection and activity. | [Inspection](../tests/operator_test.go) |
| F2.16 | Separate measured tokens and prices from visible context estimates, including missing counters and MCP response sizes. | [Coverage](../internal/usage/context_test.go), [MCP](../tests/client_test.go) |
| F2.17 | Watch active tasks, tool calls, partial and completed usage with bounded JSON snapshots and existing filters. | [Live usage](../tests/live_test.go), [tool counts](../runtime/observations_test.go) |
| F2.18 | Show pending requests, decide their scope and preview a private Actor-specific override. | [Decisions](../tests/permissions_test.go), [interactive protocol](../tests/approval_test.go) |

Run `make test` with Go. With a clean checkout of the pinned Edda revision,
`make verify` also checks the spec and builds a report from this run's Go
test results. The [reference](reference.md#development-and-license) lists the Edda reads to use first.
The [acceptance examples](../knowledge/spec/ac/) cover selection, preview, shutdown,
project status, [host-wide status](../knowledge/spec/ac/AC-0006.yaml),
[online and idle Agents](../knowledge/spec/ac/AC-0007.yaml),
[model and account selection on one instance](../knowledge/spec/ac/AC-0017.yaml) and
[approval of a second checkout](../knowledge/spec/ac/AC-0009.yaml).
The Go tests exercise these cases. Edda's independent model runner
still needs an adapter.

## Application integration

The [application interface](reference.md#running-a-task-from-an-application)
is available for local testing. Give each application its own `compose.yaml`
and Agentfiles. Use the same `-p NAME` on every command for that application.
Keep real tasks out of `send`, which takes text on the command line.
Project names separate registries. They provide no OS isolation.

### One task per Process

| Requirement | Observable result | Checks |
| --- | --- | --- |
| F1.7 | A request starts one Process and returns a result. An Actor refuses further work when it reaches its limit. Retries report status without launching again or replaying sensitive data. | [Task tests](../tests/task_test.go) |
| S1.7.1 | A trusted backend uses the [stdio application API](reference.md#local-application-api) to run, inspect and stop work on one Actor. | [MCP client](../tests/api_test.go) |
| S1.7.2, S1.7.3 | Deliver scoped updates on an existing turn. Share claims, optional reservations and findings on the board. | [Inbox](../tests/inbox_test.go), [workspace board](../tests/board_test.go) |
| S1.3.1, S2.6.1 | An operator follows Process events and can stop one task without interrupting siblings or a replacement. | [Lifecycle tests](../tests/events_test.go) |
| S1.3.2 | Keep a selected Agent online until stopped, explicitly released or idle for its configured interval. Preserve independent task sessions. | [Strategy tests](../tests/resident_test.go), [Docker Agent](../tests/engine_test.go) |
| F1.8 | A named connection binds one Actor, Identity, Role and driver to a host profile. Missing or mismatched profiles refuse the task. | [Connection tests](../tests/task_test.go) |
| F1.9, S1.9.1 | Docker Agent runs one native model with Manager's approved MCP tools. Manager checks the final reply and records the engine session ID. | [Stream checks](../internal/driver/events_test.go), [binary integration](../tests/engine_test.go) |
| S1.9.3 | Run [Claude Code and Codex CLI](../examples/native/) directly with private profiles and Process-scoped Manager tools. | [Native streams](../internal/driver/native_test.go), [CLI integration](../tests/native_test.go) |
| F1.10 | Bind one host-approved profile and reject alternative logins or obsolete drivers. | [Profile tests](../tests/connections_test.go) |
| F1.11 | Expose reachable peers and one-hop messaging over MCP. Bind the caller to a live Process and check the network and tool grants on each call. | [MCP tests](../tests/messages_test.go) |
| F1.12 | Route questions between model Actors with independent profiles. Allow other clients to attach over stdio for the lifetime of their session. | [Delegation tests](../tests/messages_test.go), [external client checks](../tests/client_test.go), [live team](../examples/providers/) |
| F1.13 | Stream turns and reconnect to an in-memory conversation. Bind retained context to the original team and private connection. | [Interactive clients](../tests/session_test.go) |
| F1.14 | Apply daily token and cost budgets and concurrency limits. A finite task deadline wins over unlimited duration. Agent idle expiry never cuts a task short. | [Task limits](../tests/limits_test.go), [shell timeouts](../internal/shell/duration_test.go), [daily accounting](../runtime/limits_test.go) |
| F1.15 | Use one task slot per Actor by default. Allow bounded parallel work when configured. | [Parallel tasks](../tests/concurrency_test.go) |
| F1.16 | Request a message to one teammate and check host policy and approval again at delivery. | [Host checks](../tests/approval_test.go), [expiry](../runtime/permissions_test.go) |
| F1.17, F1.18 | Attach read-only volumes and approve workspace inspection and file access separately. | [Volume tests](../tests/volumes_test.go) |
| F1.19, S1.19.1 | Run commands and scripts in the offline shell with bounded output. | [Shell](../tests/shell_test.go), [scripts](../internal/shell/checkpoint_test.go) |
| S1.19.2, S1.19.3 | Give an instance a live Docker terminal and ask before attaching an additional checkout. | [Profiles and approvals](../tests/terminal_test.go), [Docker Agent](../tests/terminal_engine_test.go) |
| F1.20, S1.20.1, S1.20.2 | Persist workspace files by instance, isolate concurrent projects and enforce a single writer per instance. | [Workspace](../tests/runner_test.go), [instances](../tests/instances_test.go) |
| S1.20.3 | [Choose a model per turn](reference.md#choose-a-model-per-turn) on the approved accounts of one private connection. Keep the instance and files while separating approvals by account and model. | [Instance selection](../tests/selection_engine_test.go), [team generation](../internal/driver/engine_test.go), [binding](../internal/driver/workspace_test.go), [API](../tests/api_test.go) |
| F1.21, S1.21.1, S1.21.2 | Isolate a development copy, prepare a review handoff and check a candidate. | [Development](../internal/shell/development_test.go), [handoff](../tests/handoff_test.go) |
| F1.22 | End each Manager tool result a model task receives with its own model calls, context, tokens, cost and time left. | [Meter](../tests/meter_test.go), [format](../runtime/observations_test.go) |
| F1.23 | Start each model run on the Actor's own untrusted notes from `$HOME/MEMORY.md` in its saved workspace or development copy, or a line saying why none are shown. | [Notes](../tests/notes_test.go), [reading](../internal/shell/notes_test.go) |

### Compare model workflows

Use the [Agentfile workflow](../README.md#choose-a-workflow) to compare
`freehand` with `direct` on the same model, Role, tool grants and limits.
Start each trial with a fresh workspace and request ID. Include a task that
needs no tools, a large table with a known answer and a follow-up that changes
one requirement. Check the answer against the current requirement first.
Then compare completion time, tool calls, MCP reply bytes and provider-reported
tokens and cost across repeated runs. Leave missing counters unknown.

The [configuration tests](../internal/driver/engine_test.go) and
[shell feedback test](../internal/services/workflow_test.go) verify what
Manager sends. They do not measure model quality or savings. A future
experiment could let a runner select which notes to replay while keeping
the Role, application instructions, grants and original history outside
its editable context.

### Agent-edited context during a task

**Offline prototype, not a Manager feature.** The agent should be able to
change what it sees on its next model call, even when there is no warning or
context pressure. This is different from editing a handoff file or packing
repeated prompts between session turns.

A loopback experiment with the standalone Docker Agent v1.171.0 ran one
restricted task with in-memory session storage, synthetic MCP tools and a
scripted OpenAI-compatible endpoint. A command hook received `messages` at
[`before_llm_call`](https://github.com/docker/docker-agent/blob/v1.171.0/pkg/runtime/hooks.go)
and returned `hook_specific_output.updated_messages` while the edit was active.

| Call | Observation visible to the model | Scripted response |
| --- | --- | --- |
| 1 | None | Request the observation |
| 2 | Original text | Replace it with a short note |
| 3 | Short note instead of the original | Clear the replacement |
| 4 | Exact original text | Finish |

The original tool ran once. The system instructions and user task stayed
unchanged. The hook changes the outbound view, not the underlying record.
The edit call itself still consumes context. This demonstrates reversibility,
not autonomous model behavior, cost savings or compatibility with every provider.

For Manager, expose a Process-scoped working transcript that the agent can
inspect and edit at any time. Apply edits to subsequent calls until changed.
Keep trusted instructions, the current request, tool grants and audit records
outside that view. Preserve valid tool call/result pairs and handle rejected
edits without repeating actions. Verify both Claude and Codex, including
resident runs and concurrent runner isolation, before enabling this in the runtime.

### When is a fresh conversation cheaper?

Keep the current session by default. A new conversation can still hit a
provider cache if the prompt prefix is identical. Conversely, editing the
beginning of an existing conversation can invalidate hits. Neither a session
ID nor a smaller request proves what the provider will charge.

For the same remaining work, estimate each option at the selected model's
rates. Use disjoint input buckets: subtract cache reads and writes from
Manager's normalized input count before pricing fresh input. Count reasoning
only once, as part of output. Missing prices or counters mean unknown, not zero.

```text
turn = fresh × input rate + reads × cache read rate
     + writes × cache write rate + output × output rate
keep = sum of expected turns with the current prefix
reset = summary + rebuilding context + sum of expected turns after reset
```

Include extra verification and retries, not just prompt tokens. For example,
if reading 40,000 cached tokens costs as much as 4,000 fresh ones, a new
6,000-token prompt is more expensive on the next turn even before summary
cost. Reset only if projected savings exceed the one-time cost with a safety
margin and the new context retains the required evidence. Manager does not
automatically reset or call a summarizer.

**Exploratory replay check.** Inspired by [SoL-Pi's ObservationPack](https://github.com/NVlabs/SoL-Pi),
we compared two identical 120-line synthetic job logs against one copy plus
an exact reference. A later correction applied to only one run. Each native
CLI answered twice per format with different labels and counts, reversing
order on the second pair. All eight answers were correct. The table shows
reported input tokens including cache reads, not billing amounts.

| CLI | Full → reference, first pair | Full → reference, reversed pair | Cache reads, reversed pair |
| --- | --- | --- | --- |
| Claude Code | 8,679 → 5,990 | 8,920 → 6,111 | 2,467 both |
| Codex | 17,576 → 15,669 | 17,336 → 15,549 | 9,472 both |

For the reversed pair Claude Code estimated $0.0269 → $0.0157, not a
subscription charge. Its first pair had different cache reads. Codex did not
report dollars. The shorter runs were not faster. These were fresh CLI calls
with a prototype explanation before the history, not a warm Docker Agent
benchmark. The implementation puts the explanation at the first reference
to preserve the earlier prefix. [Replay tests](../internal/driver/conversation_test.go)
check the bytes, not provider caching. No Pi package or log archive is needed.

### First adapters

| Pilot | What the application owns | What to verify with synthetic tasks |
| --- | --- | --- |
| Structured chat | Mask names before passing `{system, prompt, schema}` as `input`. Validate the answer, restore names and authorize actions in the application. | Run one turn with no tools, MCP servers or saved session. Reject malformed results and timeouts. Check that a unique test string stays out of logs and history. |
| CortexOS review | Map a reviewer to an approved CortexOS type. CortexOS creates each run's account and workspace, enforces tool and time limits and supervises the worker. | Submit two reviews through the same Actor. Match each Process to a distinct CortexOS run and read its own answer. A completion status alone is insufficient. |

The [Docker Agent check](../tests/engine_test.go) runs the standalone binary
against a loopback endpoint with dummy credentials. Other tests use
protocol fixtures and a disposable CortexOS operator socket. Live checks
of the migrated application profiles remain open.

### CortexOS connection

The review Actor uses Role `goldfish` and an Agentfile with `version: 1`
and `driver: cortexos`. The private file at `manager -p cortexos connection path`
binds its connection to the operator socket and an application-owned reader.
This connection lists no accounts: a socket makes it a CortexOS binding.

```yaml
version: 3
connections:
  reviews:
    actor: goldfish
    identity: cortexos
    role: goldfish
    socket: /absolute/path/to/operator.sock
    answer_reader: /absolute/path/to/authorized-reader
```

Set `connection: reviews` on the Actor. Send only `{"prompt":"…"}` as
`input`. The [driver](../internal/driver/cortexos.go) submits a typed
review and waits for `state done`. CortexOS creates `proc.<backend_id>`
and controls the workspace, model and tools. Manager passes only
`/answers/<backend_id>` as an argument to the trusted reader. The reader
must authorize access through the application and return a JSON record
on stdout with the same `path`, `kind: answer`, `content_encoding: utf-8`
and nonempty `content`. Treat the returned content as untrusted.

The reader is an application integration dependency. Manager neither
ships a signed-in reader nor reads a browser session. Connection checks
verify the local socket and executable paths. The actual request can
still fail if the reader lacks permission or the answer is missing.

## Portability and capacity

Run the lifecycle tests against a second backend. Measure idle Actors,
live Processes, start latency and recovery time separately. Record the
hardware and storage configuration.

## Open decisions

How should authors customize a shared team when additive includes are
insufficient? How should an operator rotate a private profile across
hosts while active turns finish?

Remote MCP services, credentials, automatic scaling, billing and task
routing are outside the local proof. Managed hosting and paid support
could use the same open-source definitions and runtime.

[Architecture](reference.md#architecture) · [Compose rules](reference.md#compose-a-team)
