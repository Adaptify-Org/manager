# Manager

**Docker made applications deployable. Manager makes agents deployable.**

Manager is an open-source **registry and runtime for agents**. Describe
an agent in an [Agentfile](examples/tasks/Agentfile), assemble a team in
[compose.yaml](examples/tasks/compose.yaml), and run `manager up`.
You can deploy a team without writing orchestration code.

- The **registry** pairs an Identity with a Role to create an **Actor**,
  such as Alice working as a reviewer. An Actor stays registered between tasks.
- The **runtime** starts the selected Actors and manages how long each
  model Actor [keeps its Agent online](#keep-an-actor-online). Each request
  gets a separate **Process** with its own tools, permissions and usage record.

Run `manager ps` from any directory to see which Actors are ready, online
or working. Use `manager down` to stop a team's idle workers and keep its history.

**Run models with Docker Agent or [native Claude Code and Codex CLI](#native-claude-code-and-codex-cli).** Manager supplies the Role and approved
[MCP tools](https://docs.docker.com/ai/docker-agent/tools/mcp/), checks the answer,
and records usage. Existing teams need the [migration steps](#moving-an-existing-team-to-docker-agent).

## What Manager supports

| Capability | Available today | Our vision |
| --- | --- | --- |
| Agent definitions | Set a model and [workflow](#choose-a-workflow) in an Agentfile. Optionally [choose a model per turn](#choose-a-model-per-turn) on the same runner. | Share model policies across teams. |
| Deployment | Preview changes and [keep an Actor online](#keep-an-actor-online) until stopped, until its assignment ends or until an idle timeout. | Deploy teams across hosts and scale them independently. |
| Tools and access | Use permissions and logical networks to control access to built-in MCP tools. | Deploy MCP servers alongside agents and manage their secrets. |
| Agent shells | Start with an [offline sandbox](#give-an-agent-a-shell), [resume saved work](#resume-work-across-sessions) or grant one runner a [live terminal](#give-one-runner-a-live-terminal). | Manage saved workspaces across hosts. |
| Memory and storage | Keep handoff notes in `/work/MEMORY.md` when persistence is enabled. [Mount read-only volumes](#mount-storage-on-an-agent) to browse files, search for text and inspect Git changes with approval. | Connect to CortexOS memory and choose which Actors share it. |
| Communication | [Connect model Actors and external MCP clients](#run-a-team-with-real-providers) to discover teammates and exchange questions and replies. Model Actors can [see who is working on what](#workspace-board) and [receive updates](#actor-inbox) during a turn. | Respond to events and deliver messages across hosts. |
| Application control | [Run, inspect and stop a task](#local-application-api) from a trusted MCP client. [Follow Process events](#follow-a-process) without reading prompts. | Support remote application clients. |
| Operations | List every agent, monitor interrupted work with the [local daemon](#local-daemon), [trace usage](#investigate-agent-usage) across delegated tasks and [set task limits](#task-limits). | Coordinate budgets across hosts. |
| Sessions | [Talk to a model Actor](#interactive-sessions) and reconnect to a conversation held in memory. | Resume conversations after a host restart through application-owned memory. |

**The current prototype runs locally on macOS and Linux.** The bundled echo
worker repeats messages, returns skill instructions and calls a local MCP
tool. You can try it without a model key. Applications can also
[keep Docker Agent online](#keep-an-actor-online) across tasks. The CortexOS
driver delegates a supervised review to a separate CortexOS installation.

[Install](#install) · [Try it](#try-it) · [Commands](#commands) · [Projects](#projects) · [Compose a team](#compose-a-team) · [Logins](#logins-and-secrets) · [Architecture](#architecture) · [Applications](#running-a-task-from-an-application) · [Docker](#docker) · [Plan](docs/PLAN.md)

## Install

Manager ships as **one executable**. The bundled demo needs no Go, Docker
or source checkout. Model tasks require the configured [model client](#logins-and-secrets).

**Preview status** — local packages are ready to try. Public downloads
are part of the [first release](docs/PLAN.md#day-one-installation).
Developers can [build a package](#development-and-license) from source.

Choose the archive for your machine and its matching `.sha256` file.

| Platform | Apple silicon or ARM64 | Intel or AMD 64-bit |
| --- | --- | --- |
| macOS | `darwin-arm64` | `darwin-amd64` |
| Linux | `linux-arm64` | `linux-amd64` |

For example, to verify and unpack the Apple silicon preview, run these
commands in the folder containing both files. Substitute your archive name
on other platforms. On Linux you can use `sha256sum -c` in place of
`shasum -a 256 -c`.

```sh
archive=manager-dev-darwin-arm64.tar.gz
shasum -a 256 -c "$archive.sha256" &&
  tar -xzf "$archive" &&
  cd "${archive%.tar.gz}"
```

After verification succeeds, install the executable from the extracted
folder. This replaces any existing `manager` in `~/.local/bin`.

```sh
mkdir -p "$HOME/.local/bin"
install -m 755 ./manager "$HOME/.local/bin/manager"
export PATH="$HOME/.local/bin:$PATH"
manager --version
```

Add the `export PATH` line to your shell profile if needed for new terminals.

## Try it

The [example team](examples/team/) comes with the executable. Start in
the extracted folder and use a fresh registry for this walkthrough.

```sh
export MANAGER_HOME="$(mktemp -d /tmp/manager.XXXXXXXX)"
cd examples/team
manager plan
manager up
manager ps
```

The sample registers three Actors and starts two Processes. Alice has
two Roles, and only her developer Process starts by default. All three
Actors appear in `manager ps`.

| Actor | Identity | Role | After the first start |
| --- | --- | --- | --- |
| `alice-dev` | Alice | Developer | Running |
| `alice-review` | Alice | Reviewer | Registered and idle |
| `bob-review` | Bob | Reviewer | Running |

`manager up` reads `compose.yaml` in the current directory. Run it again
and check that the two Process IDs stay the same. Then ask Bob for his
review instructions and call a tool through his worker.

```sh
manager up
manager inspect alice-review
manager send alice-dev "hello"
manager skill bob-review review
manager call bob-review text.uppercase "ready for review"
```

The tool returns `READY FOR REVIEW`. Try the same call as `alice-dev`.
The developer lacks the grant and the network connection.

Start Alice as a reviewer too. Restart her developer Process and check
its history. Only the developer Process gets a replacement ID. Bring the
team down and check that all three Actors are still registered.

```sh
manager up alice-review
manager restart alice-dev
manager logs alice-dev
manager history alice-dev
manager down
manager ps
cd ../..
```

## Commands

| Command | What happens |
| --- | --- |
| `manager plan [ACTOR ...]` | Preview registration changes, grants, revocations, starts, reused Processes and pending restarts. A blocked change explains why and exits nonzero. No files or workers change. |
| `manager up [ACTOR ...]` | Register the whole team. Start the named Actors in order or use the file's `start` list. Keep existing Processes running. |
| `manager run ACTOR --json` | Run one task on a registered Actor with an available slot. Read one request from stdin and write one response to stdout. |
| `manager shell ACTOR PROJECT` | Open the approved [Docker terminal](#give-one-runner-a-live-terminal) without calling a model. |
| `manager api ACTOR` | Serve the [local application API](#local-application-api) over MCP on stdin and stdout for one model Actor. |
| `manager` or `manager tasks` | Browse a [personal task tree](examples/work/README.md). Each root starts blank or from committed Git HEAD. Children share the root’s workspace until detached. |
| `manager tui` | Start your [partner](examples/harness/README.md) in a new private task. **Tab** switches to the command center. Use `manager -c` to resume, `manager --chat-only` for no Bash or `manager --chatgpt` for direct sign-in. |
| `manager harness [options]` | Same interactive partner. Also supports scripts, single tasks, session management and [provider options](examples/harness/README.md). |
| `manager center [ACTOR PROJECT WORKSPACE_ID]` | Open the [terminal command center](#terminal-command-center) for partner chat, live activity and shared questions. |
| `manager board ACTOR PROJECT WORKSPACE_ID [needs] [--json]` | [Ask, answer or resolve a question](#exchange-questions-with-runners). See [who is working on what](#workspace-board) and what teammates have learned in a shared workspace. |
| `manager connection path` | Print the private path for this project's host configuration. |
| `manager connection check ACTOR` | Check the registered binding and local prerequisites without submitting a task. Model Actors check the configured executable. |
| `manager ps` | Group agents by project and show recent activity, including idle agents. |
| `manager ps --check` | Check available slots, task limits and local engine availability for the selected agents. |
| `manager ps -a` | Include archived projects. |
| `manager rename PROJECT LABEL` | Set a local display name while keeping the original project key. |
| `manager archive PROJECT` | Hide a project after stopping workers and closing sessions. Use `manager restore PROJECT` to bring it back. |
| `manager ps --filter status=online` | Show model Actors with an attached Agent, including those between requests. |
| `manager ps --filter status=working` | Show model Actors with active requests. |
| `manager daemon start` | Monitor all projects in this Manager home for interrupted work. |
| `manager compose ps` | Show the current project's team, including idle Actors. |
| `manager stats` | Rank Actors by measured tokens across projects. Add an Actor name for individual runs. |
| `manager permissions` | See pending requests and active grants. Add `--all` for earlier decisions. |
| `manager mount ACTOR` | List declared, saved and live mounts. Add `NAME:/target:ro` to attach and `--save` to remember it. |
| `manager unmount ACTOR /target` | Detach a local volume and revoke outstanding reads on it. |
| `manager stats --live` | Watch active requests, tool calls and totals as tasks finish. |
| `manager trace ID` | Follow delegations and compare reported tokens with visible context sizes. |
| `manager session ACTOR` | Start an interactive conversation with a registered model Actor. |
| `manager mcp ACTOR` | Attach an external MCP client to its own registered Actor over stdio, or use a running echo worker for testing. |
| `manager logs -f [ACTOR]` | Follow starts, delegations, tool counts and endings. Omit `-f` for a single listing. Entries exclude messages, tool arguments and skill contents. |
| `manager events [--json]` | Follow active and new Processes. Select one with `--process ID` or `--request-id ID` to exit when it finishes. |
| `manager stop PROCESS_ID [--request-id ID]` | Stop one resident worker or active model task. Check the returned status for the actual outcome. |
| `manager inspect [PROJECT/]ACTOR` | Show the agent's purpose, effective tools, connection and activity. Add `--check` to verify local readiness. |
| `manager start\|stop\|restart ACTOR` | Operate on a registered Actor. A restart uses the last saved definition. |
| `manager done ACTOR` | Release an on-demand Agent after the assignment ends. New work wakes it. |
| `manager down` | Stop resident workers in this project. Keep registrations and history. Stop individual tasks separately. |

For example, `manager plan bob-review alice-review` previews two targeted
starts. Run `manager up bob-review alice-review` to apply the same selection.
Duplicate names count once. An unknown name rejects the entire request
before registration. To guard against registration changes between commands,
use `manager up --if-revision N` with the current revision from `plan`.

Workers run in the background by default. With `manager up --foreground`,
Ctrl+C stops only the Processes this invocation launched. If all requested
Processes were already running, the command returns immediately.

Use `manager list` for the full registry or `manager history ACTOR` for one
Actor's runs. Each of `actor`, `identity`, `role`, `network` and `process`
accepts `list` or `inspect NAME`. For example, `manager role inspect reviewer`
shows the registered Role. Use a Process ID for `manager process inspect`.

## Investigate agent usage

Start with `manager stats --since 24h`. The busiest Actors by total
tokens come first. Compare `RUNS`, `AVG` and `MAX` to distinguish a busy
Actor from a single expensive request. `MEASURED` shows how many runs
reported tokens. Only those runs contribute to the average.

| Question | Command |
| --- | --- |
| Which Actors used the most tokens in the last 24 hours? | `manager stats --since 24h` |
| Which workflows used the most tokens including delegated work? | `manager stats --by workflow --since today` |
| Which individual request was the largest? | `manager stats --by request --since 24h` |
| How much did each profile use? | `manager stats --by connection` |
| How much context did this conversation replay? | `manager stats --filter session=ID --details` |
| Which requests made `chat` expensive? | `manager stats chat --since 24h` |
| What ran under a particular profile? | `manager stats --filter connection=work --details` |
| How much did failed model tasks use? | `manager stats --filter driver=docker-agent --filter status=failed` |
| Which runs did `builder` delegate? | `manager stats --filter from=builder --details` |
| What did one project use? | `manager -p reviews stats --json` |

For a single snapshot, omit `--since` for all recorded history. Use `--since today` from midnight
UTC. Durations such as `30m` or `168h`
select runs by start time. `--details` lists runs largest first. Naming an
Actor turns on details automatically. Filter by `project`, `project_id`,
`actor`, `identity`, `role`, `status`, `process`, `driver`, `model`,
`connection`, `request_id`, `from`, `parent_id` or `session`. Add `--json` to export
the same selection with totals and per-Actor measurements.

`--by` groups each project's selected runs by `actor`, `identity`, `role`,
`connection`, `model`, `session`, `workflow` or `request`. A workflow is
the Actor that started a chain of tasks. Grouping by request keeps each
chain separate. The model column uses the configured model and shows
`(default)` when the provider chose it. In JSON, grouped rows use `group`
in the `actors` array. Ordinary Actor rows keep their `actor` field.

### Watch active work

Run `manager stats --live` to see who is working, for how long and under
which connection. The default view includes active tasks and tasks that
finish while you watch. Even a short task between refreshes contributes
once to the next total. Use Ctrl-C to stop watching. Agents keep running.

```sh
manager stats --live
manager stats --live --by workflow --since today
manager stats --live --details --interval 2s --count 10 --json
```

An explicit `--since` selects by start time as in a single snapshot.
The default refresh is one second, with a minimum interval of 100 ms.
Each line of live JSON is a complete snapshot. Read the latest totals
directly. Adding successive snapshots would count the same tasks again.
Live JSON includes active runs. Add `--details` for completed runs too.

A running model task shows `pending` until its provider reports totals.
An external MCP client owns its own model usage. Manager can observe
its calls without seeing its tokens. In one project, `manager logs -f`
shows the sender and parent when a delegated task starts. A `tool_calls`
entry gives the cumulative count per Process and tool at observation
or completion. It cannot reconstruct exact invocation times.

### Trace one request

Take a request ID from `manager stats --by request` or the Process ID
printed beside `Largest run`. For example, a request to a review team
might produce this tree.

```text
$ manager -p reviews trace review-42
writer       1200 tokens
    manager.list=1 manager.send=1
└── reviewer  650 tokens

2 runs, 1 delegated, 1850 tokens (2/2 measured)
```

The tree follows recorded parent Process IDs. Looking up the child
returns the whole chain. Each row shows the tokens used by that Actor
alone. Tool counts show attempts by name. A call to a teammate with its
own Process has a child row. Counts do not establish the order of calls.
For long-lived clients, the root can span several questions.

Use `manager trace ID --json` for a nested `root` with `children` and
overall `totals`. Missing parent links produce an incomplete trace when
detectable. If two projects used the same ID, select one with `-p` or `-f`.

Each run identifies its request, Process, Role, registration revision,
driver, configured model if specified, selected connection and outcome.
For delegated work, match `parent_id` to the calling Process. The callee
has its own token count. Use opaque request IDs to correlate with application
records without putting sensitive information into an ID.

### Reading the numbers

- **Tokens** equal input plus output. Cache reads and writes are part
  of input. Reasoning tokens are part of output. Manager adds the token counts from each
  Docker Agent `last_message` once and skips snapshot updates. For native
  clients it uses the final turn report. Claude reports fresh and cached
  input separately; Codex includes cached tokens in input. A failed result
  can still consume tokens.
- **Visible context** in `trace` lists the largest components first.
  `prompt`, `system`, `role` and `schema` measure the request fields and
  Role brief. `history` measures serialized conversation replay. A repeated
  session prompt matches an earlier retained prompt exactly. `framing`
  includes Manager's instructions, separators and encoding overhead.
  **Visible total (once)** adds each recorded component once. In
  `trace --json` and detailed stats, `context_total` gives the summed
  `bytes` and `rough_tokens` for that run. It is absent when there are
  no measurements of visible context. `answer_bytes` measures the
  successful answer separately.
- **Rough token sizes** use one token per four bytes, rounded up per
  component. Language and encoding can change this ratio substantially.
  Only provider counters enter totals and budgets. Provider instructions,
  additional tool context and replay may be invisible. After a tool
  returns, a model can process earlier context again in the same turn.
  Subtracting the visible estimate from the provider's input count cannot
  tell you how many tokens each step used. Manager does not
  inject local worker skills into model tasks. Missing components
  on older records cannot be reconstructed.
- **MCP sizes** cover the latest teammate instructions, the latest tool
  definitions as JSON and the combined text of observed successful results.
  The client decides what to pass to the model. Manager records sizes and
  counts without saving task bodies, tool arguments or answers.
- **Tools** count observed Manager MCP calls by name in model client
  events or an attached MCP client. Discovery during startup is excluded.
  Tool counts do not measure tokens per tool.
- **Coverage** shows how many runs reported each measurement. In detailed
  JSON, `token_status` distinguishes `reported` (including zero), `pending`,
  `no_record`, `missing`, `invalid` and `unavailable`. When cache reads are
  reported, `input_excluding_cache_reads` includes cache writes.
- **Estimated USD** uses positive Docker Agent `usage.cost` or Claude Code
  `total_cost_usd`. Codex CLI reports tokens but no price. A daily USD
  limit can therefore block later runs with `cost_unavailable`.
  A zero can mean missing pricing, so Manager displays a dash for it. This is a partial estimate when only some runs report cost.
  Manager has no visibility into subscription balances or actual invoices.

Stats reads local snapshots and makes no provider requests. Runs from
before metering, interrupted runs and external clients can lack token
counts. Resident supervisors and echo workers are excluded. Use `manager ps` for live
Processes, including tasks that have yet to report usage.

## Keep an Actor online

An **online** Actor has a live Agent. A **ready** Actor can start one.
An online Agent can be **idle** between tasks without sending model prompts.

```mermaid
stateDiagram-v2
    [*] --> Ready: register with a valid binding
    Ready --> Online: start or wake on new work
    state Online {
        [*] --> Idle
        Idle --> Working: admit a request
        Working --> Idle: last request ends
    }
    Online --> Ready: stop, done or timeout while idle
```

Choose a strategy on the Actor in `compose.yaml`. In the
[tasks example](examples/tasks/compose.yaml), keep the Roles, Identities
and assignments. Replace the `actors` section and add a top-level `start` list.

```yaml
actors:
  chat:
    identity: assistant
    role: chat
    agentfile: Agentfile
    connection: company-chat
    strategy: idle
    timeout: 30m
start: [chat]
```

After you [bind the private profile](#logins-and-secrets), run these
commands from `examples/tasks`. The explicit `chat` selection also works
with the unmodified example, which has no `start` list.

```sh
manager -p support up chat
manager -p support ps --check
manager -p support inspect chat
manager -p support stop chat
```

| Strategy | When the Agent goes offline |
| --- | --- |
| `always` (default) | You run `manager stop ACTOR` or `manager down`. |
| `on-demand` | Your application declares the assignment complete with `manager done ACTOR`. A reply can be one of several turns. |
| `idle` | No requests have been active for `timeout`. Use a positive duration such as `30m`. |

Any strategy accepts an explicit stop. Finish or cancel active requests
first. `manager stop PROCESS_ID` with a **task** ID cancels that task and
leaves the Agent online. The idle clock starts when the last request ends.
It never interrupts a tool call or an approval wait. Only `idle` accepts
`timeout`. [Task limits](#task-limits) control execution time separately.

`done` applies to the whole Actor, including all its runner instances.
Call it when all assignments sharing that Actor have finished. The next
request wakes an Agent released by `done` or idle expiry. An explicit
stop clears automatic wake. Registration alone (`manager compose apply`)
also leaves the Actor available for a one-shot `run` until you start it.

Each request gets a fresh restricted Docker Agent session with its own
Process ID, tool grants and usage. Keep conversation context with
`manager session` or in the application. Releasing an Agent preserves
registrations and [persistent workspaces](#resume-work-across-sessions).
Use `manager restart ACTOR` after changing the executable, private profile
or `agent.env`. A changed binding blocks reuse. If Docker Agent cannot
confirm session cleanup, Manager fails that request and blocks new work on
the affected Agent until restart.

## Interactive sessions

With the [provider team](#run-a-team-with-real-providers) registered,
run `manager -p providers session codex`. Type one prompt per line.
Each turn can use the tools allowed by both the team and its private
connection. Provider usage can incur charges. EOF ends a foreground
conversation. To reconnect after closing your terminal, start detached.

```sh
session=$(manager -p providers session codex --detach)
manager -p providers session codex --resume "$session"
# Send EOF to disconnect, then reconnect using the same ID.
manager -p providers session codex --resume "$session"
manager -p providers stats --filter session="$session" --details
manager -p providers session codex --close "$session"
```

A detached session is a local process with a private Unix socket. It
expires after 30 minutes without a client request. Its history disappears
on close, expiry or host restart. `manager ps` counts open sessions, including
those waiting for input. Only an active turn occupies a task slot. Close detached sessions with `--close`.

Each conversation holds up to 16 successful exchanges and 64 KiB of
serialized history in memory, evicting whole turns oldest first. An
oversized exchange can empty that history. Each turn starts a fresh
provider invocation with the retained conversation in the prompt.
This replay can consume input tokens. Failed turns stay out of context.
After the first successful turn, Manager pins the selected profile.
If the registration revision or profile configuration changes, start a
new session. Turns within a session run one at a time. Independent
sessions can run in parallel when the Actor has enough slots.

### Reduce replay without resetting the conversation

By default, Manager replays the original retained turns. To opt in to exact
references, set `pack_repeats: true` in a `freehand` Agentfile. With this
setting, if two **earlier** prompts of at least 2 KiB match
byte for byte, Manager can replace the later copy with a one-based `prompt_ref`.
The original text stays in the same request. The current task and every
answer remain intact. This applies to either [approved model](#choose-a-model-per-turn)
on the same runner. `direct` always replays the original exchanges.

Manager uses a reference only if it saves at least 1 KiB after the explanation.
It preserves the preceding serialized turns when appending history, makes no
summary call and starts no extra conversation. Eviction still uses the original
16-turn and 64 KiB limits. A provider may or may not cache the prefix.

`manager trace ID --json` reports `usage.history_bytes` for the actual replay
and `usage.history_saved_bytes` when references reduced it. These are byte
counts, **not dollar savings**. Compare `manager stats --filter session=ID --details`
with the provider's cache read, write and output rates before choosing to
[reset or continue](docs/PLAN.md#when-is-a-fresh-conversation-cheaper).

### Stream turns from an application

Keep `manager session ACTOR --json` open or add `--resume ID`. Write one
[task request](#running-a-task-from-an-application) per line with a fresh
request ID. Read one JSON event per line. Wait for `result` before sending
the next turn. Ordinary `manager run ACTOR --json` stays single-response.
If you [select a workspace](#separate-runners-of-the-same-actor), send the
same `workspace_id` on every turn, including after reconnecting.

| Event | Meaning |
| --- | --- |
| `session` | The stream is open. Only detached sessions support reconnecting. |
| `started` | Manager admitted a task and assigned `process_id`. |
| `tool` | The provider announced an approved Manager tool. |
| `delta` | Provisional answer fragment. Display only. Native clients and schema-constrained requests omit previews. |
| `result` | Final task status with a validated result or a safe error code. A refused request can go straight to this event. |

## Task limits

Add a top-level `limits` block to a project's `compose.yaml`. All fields
are optional. This example allows three concurrent provider tasks across
the team. It limits each task to ten minutes and sets daily budgets.

```yaml
limits:
  tokens: 100000
  cost: 5.00
  duration: 10m
  concurrency: 3
```

An Actor accepts one task at a time by default. To allow two independent
requests or session turns on the same agent, set `limits.concurrency`
under that Actor in `compose.yaml`.

```yaml
actors:
  chat:
    identity: app
    role: chat
    agentfile: Agentfile
    connection: approved
    limits: {concurrency: 2}
```

Each task gets a separate Process and uses the Actor's approved profile.
The Actor returns `actor_busy` when all its slots are occupied. The team
limit still applies across Actors. Wait for occupied slots to drain before
removing them. The resident Docker Agent supervisor holds its own lease
and leaves all task slots available.

Actor limits also accept `tokens`, `cost` and `duration`. Both budgets apply.
The shortest explicit duration or Agentfile `timeout_seconds` wins,
up to ten minutes. With neither set, the default is two minutes.
Set `limits: {duration: unlimited}` on the team or Actor to remove the
default task and shell command deadlines. Any explicit finite team, Actor
or Agentfile timeout still wins. Stop and cancellation still apply.
Run `manager plan` before `manager compose apply`. Project limits survive
partial registration. Use `limits: {}` to clear the project policy.

**Budgets govern admission.** Manager checks usage before preparation
and again under the project lock. Runs that start on the same UTC day
count together, including failed and delegated tasks. Already admitted
tasks can exceed a budget before their providers report usage. A timeout
ends Manager's wait and an external service may still finish the job.

`token_limit`, `cost_limit` and `concurrency_limit` refuse a new task
without starting a Process. With a matching budget enabled, missing
measurements on a completed task that day block further tasks in scope
with `tokens_unavailable` or `cost_unavailable`. This includes older
history. Use a cost budget only where the provider reports USD estimates.
Use `manager stats --since today` to check coverage. Echo workers and
external MCP clients consume no task slots. Their model-backed delegates do.

## Projects

`manager ps` groups agents by project across the current `MANAGER_HOME`.
The heading distinguishes a directory from a named project selected with
`-p`. Each model row shows the driver, state, activity, strategy, task count
and latest task start and result. A supervisor restart leaves that result
intact. `never` means the Actor has no recorded runs.
`SLOTS` appears for parallel work and `SESSIONS` appears for open conversations.
Totals count model Actors once by state and once by activity. The Process
column labels the supervisor `agent=ID` and each request `task=ID`.
Use `manager history ACTOR` for both kinds of Process.

Plain `ps` reads the local registry, policy and binding without starting
workers or probing providers. A launch in progress appears as `starting`.
Model Actors show `online` while attached, `ready` when their local
configuration and limits allow a start, or `blocked` when they do not.
Activity is separate. An online Agent can be `idle` or `working`.
Use `manager ps --check` to check the engine and binding. A successful
local check says nothing about provider credentials or quota.

| What you want to see | Command |
| --- | --- |
| Identity and Role for each Actor | `manager ps --details` |
| All live Process IDs, including supervisors | `manager ps -q` |
| Online Actors, including those between turns | `manager ps --filter status=online` |
| Model Actors doing work | `manager ps --filter status=working` |
| Docker Agent Actors across projects | `manager ps --filter driver=docker-agent` |
| Every Actor with the reviewer Role | `manager ps --filter role=reviewer` |
| Idle Actors in projects named `reviews` | `manager ps --filter project=reviews --filter status=idle` |
| One named team with its registry revision | `manager -p reviews ps --json` |
| The whole team in the current directory | `manager compose ps` |

Filters match `project`, `project_id`, `actor`, `identity`, `role`,
`driver`, `process` or `status` exactly.
Different fields must all match. Repeat a field to accept any of its
values. Status filters accept `running`, `starting` and `idle`, plus
`online`, `ready`, `blocked` and `working` for model Actors.
`--all` and `--quiet` are the long forms of `-a` and `-q`.

For scripts, `manager ps --json` returns an `actors` array with `project`
and `project_id` on every row. Use `active` and `capacity` for slot usage,
`processes` for matching live IDs and `sessions` for open session IDs. Empty lists are
omitted. For model Actors read `state`, `activity`, `strategy` and
`agent_process`. The supervisor occupies no task slot and contributes no
runs. `last_task_id` identifies the latest task. The legacy `status`
field reports task activity. The original `process` field holds the latest
matching live ID. Filtering by ID narrows the IDs shown while the Actor's
activity and occupied slots still reflect all its tasks.
The table adds the ID to duplicate project
names. Older registries show their ID until the next project write.
Use `manager compose ps --json` for the previous single-project response.
If a registry cannot be read, Manager reports the error on stderr, lists
the readable projects and exits nonzero.

### Check agent readiness

```sh
manager ps --check
manager ps --check --filter driver=docker-agent
manager ps --check --json
manager inspect reviews/reviewer --check
```

Manager checks only the selected rows. It checks free slots and budgets
before probing the host-approved engine. Its connection name appears
under `PROFILE`. A check never sends a task,
reserves a slot or verifies remaining provider quota.

| Check | Meaning |
| --- | --- |
| `ready` | The local checks passed. Another request can still take the slot. |
| `busy` | The Actor has no free slots. |
| `concurrency limit`, `token limit` or `cost limit` | A configured limit is blocking new work. |
| `engine unavailable` | The configured client failed its version check. |
| `agent starting` | The supervisor has reserved the Actor and is waiting for Docker Agent. |
| `agent restart required` | The private binding changed. Finish active work and restart the Actor. |
| `agent unavailable` | Manager cannot use the resident Agent. Check its history and restart after active work ends. |
| `connection unavailable`, `invalid`, `unsafe` or `denied` | Check the project's private host bindings and permissions. |
| `configured` | The CortexOS socket and answer reader are present. No review was submitted. |
| `needs client` | An external MCP client owns the model and login. |

For scripts, read `readiness.state`, `readiness.reason` and
`readiness.connection` in each checked row. A blocked agent is a result
in the list. Registry errors still cause a nonzero exit.

### Name and inspect a project

Give an existing project a label independent of its provider. This example
keeps the original `reviews-codex` key for the application's commands.

```sh
manager rename reviews-codex Reviews
manager ps --filter project=Reviews
manager inspect Reviews/reviewer
manager -p reviews-codex inspect reviewer --json
manager rename Reviews reviews-codex
```

The label appears in terminal reports. Filters accept the label or the
original key. Use the original key with `-p`. The registry ID, login
bindings, running Processes and history stay in place. Names are case
sensitive. Use the registry ID if two projects share a name.

`manager inspect ACTOR` prefers the current project. If the Actor is
absent there, Manager looks for one visible match across projects.
Use `PROJECT/ACTOR` to resolve ambiguity or inspect an archived project.
Explicit `-p`, `-f` and `--legacy` selectors always stay in their project.

The terminal view shows the registered Role brief, effective skills and
MCP tools, connection, limits and last activity. `--check` adds the
current local check. The last run may have used a different profile.
Profile names identify configured connections. They do not reveal
account details or subscription plans.

Pipes return JSON. Use `--json` to request it explicitly or `--json=false`
to capture the terminal view. The `activity` object holds the `ps` row.
`activity.last_task_id` identifies the latest model request even if
`last_process_id` points to a newer Agent supervisor.

### Clean up the agent list

`manager down` stops workers and keeps the team registered. To put away a
preview or an old project, use its exact, case-sensitive project name.

```sh
manager archive preview
manager ps
manager ps -a
manager restore preview
```

An archive hides a project from global `ps`. It preserves bindings,
run history, usage reports and project commands. Close open sessions,
finish active tasks and stop online Agents before archiving.
A new Process or a registration change
brings the project back automatically. An open session also keeps it visible.

If two projects have the same name, use the `project_id` from
`manager ps -a --json`. You can also use the `name@id` shown in the heading.
The `[archived]` label identifies hidden projects in `ps -a` and scoped views.

### Local daemon

The optional daemon checks projects in one private Manager home every
second. It records an exit when a Process loses its lease, even if nobody
runs another command. The CLI continues to work with the daemon stopped.

```sh
manager daemon start
manager daemon status --json
manager daemon stop
```

Starting it twice keeps the same supervisor. Status reports its PID, the
number of projects and problems in the last scan. Control stays on a
private Unix socket. Stopping the daemon leaves workers and conversations
alone. It never submits or retries model requests. Start it again after a
host restart if you want continuous monitoring.

### Selecting one project

The directory containing the entry file identifies a project. Two folders
named `team` have separate registries. Files in the same folder share one.
From elsewhere, run `manager -f examples/team/compose.yaml ps` to select
that directory, or use the same explicit name on every command, such as
`manager -p reviews up` and `manager -p reviews down`. A named project
has its own registry and works across directories. A project selector
limits `ps` to its team. Commands that change registrations or stop
workers, including `down`, operate on one project.

Keep the same `MANAGER_HOME` across shells. The default is `~/.manager`.
Use a short path to a private directory you own (mode `0700`) for the Unix
sockets.

**Upgrading from an unscoped registry** — use `manager --legacy ps` and
`manager --legacy down` to reach earlier workers. Existing state stays
in place. Directory projects start independently. `MANAGER_HOME` takes
precedence over `AGENT_RUNTIME_HOME`. With neither set, Manager uses an
existing `~/.agent-runtime` registry if `~/.manager` has none.

## Compose a team

The [sample team](examples/team/) is self-contained. Copy the directory
to start a new team. Keep the references inside the files relative so
the team can run from a different location.

| File | What it declares |
| --- | --- |
| [Agentfile](examples/team/Agentfile) | Which driver runs the agent, which instruction sets it carries and which permissions and MCP tools it requests |
| [catalog.compose.yaml](examples/team/catalog.compose.yaml) | Which Identities, Roles, assignments and logical networks exist |
| [compose.yaml](examples/team/compose.yaml) | How to bind Actors to the catalog and Agentfile, and which Actors to start |
| [review.compose.yaml](examples/team/review.compose.yaml) | How to reuse the whole team and start one additional Actor |

Alice holds two Roles. Alice and Bob share the Reviewer Role. Charlie
has no Role yet, and nobody holds the Auditor Role. An Actor selects
one Identity and one of its assigned Roles.

The entire review file is three lines.

```yaml
version: 1
include: [compose.yaml]
start: [alice-review]
```

- **Resolve** each include and Agentfile relative to the file that names it.
  References must stay inside the entry file's directory tree.
- **Combine** assignments and start lists without duplicates, in first-seen
  order. Reuse identical named definitions. Reject conflicting definitions,
  include cycles, unknown fields and invalid assignments before saving.
- **Resolve and inspect** with `manager config -f review.compose.yaml`.
  Both `config` and `check` work without opening a registry. Use
  `manager plan -f review.compose.yaml` to compare with the current project.
- **Register** with `manager compose apply FILE`. Supplied records replace matching
  names, including the complete assignment list for each supplied Identity.
  Omitted records remain registered. Use `manager compose apply --if-revision 1 FILE`
  to reject an edit if the current revision has changed.
- **Run** with `manager up -f review.compose.yaml` to start all three Actors.
  Removing an Actor from the start list leaves its Process running.
  Use `manager stop ACTOR` explicitly.

Manager uses its own Compose format. Run these commands from the team directory or supply a path to the file.

### Choose a workflow

The Role describes **what** an Actor is responsible for. The Agentfile's
`workflow` guides **how** it approaches a task. It does not change the model
client. You do not need to install Freehand.

```yaml
version: 1
driver: docker-agent
model: openai/gpt-5
workflow: freehand  # default when omitted
```

- **`freehand`** leaves the approach and verification to the model. There is
  no routine metrics line. Manager only flags conditions that could change the
  next decision:
  - **Missing history.** After [session history](#interactive-sessions) has
    evicted an exchange, subsequent requests include `history_truncated: true`
    outside the prompt. The model can ask for missing details rather than
    assume it has the full conversation.
  - **Short deadline.** If the remaining task time is shorter than one full
    shell command, the next successful shell reply adds a separate note like
    `[Manager: about 12s left for this task]`. This is an estimate based on
    Process start and the configured task limit. It appears at most once per
    shell session and never for an unlimited task.
- **`direct`** keeps the original Manager instructions and replies without
  these notices. Use it when the application or Role specifies how to work.

**Personal task chat:** `manager tui` (also `manager harness`) starts an untitled
[task](examples/work/README.md) with its own workspace. Live Bash starts from
committed HEAD or blank outside Git. If you accept, commands run as your user with
network access, not in a sandbox. Real edits are immediate. For a separate
offline Git copy, use `-repo` and `-branch` instead. New conversations embed
[GoHand’s Go runtime](third_party/gohand/README.manager.md) inside Manager’s
TUI. Manager owns permissions, shell execution and saved sessions.
`manager --claude` instead runs the [official Claude Code client](examples/harness/README.md#use-a-claude-pro-or-max-plan-with-claude-code)
with a Pro/Max login. No proxy is required. Check Claude's usage-credit
settings before sending prompts. `/login` shows connection-specific sign-in
help and `/retry` reviews a paused authentication request.
Enter queues a follow-up while it works. `/board`
opens Board alongside chat. Agent and Board share one divider, with about
60% of the width for chat by default. Use `/split 35` for a 35% chat pane
(25–75, subject to minimum widths), or `/split auto` for the automatic
layout. Saved conversations remember the preference. Below 80 columns, focus one pane at a time.

Private ideas stay separate from the open workspace’s goals, evidence and
questions. Drag over chat text and press **Ctrl-S**, or use `/save` for the
last reply. Edit the excerpt and press Enter to save; **r** returns to the
bookmarked exchange in a saved chat. Click **New idea** or press **i** or **n** on
Board to write a note. **c** saves an unsent draft, and **w** bookmarks the running or last request. Enter on a card puts it in the draft,
not the queue. [Share a goal](#shared-goals) only when others should see it.

`/manager` opens a separate, tool-free Personal Manager in a
GoHand chat, even while the worker is busy. Ask “What did we put aside?”
**Ctrl-R** cycles through up to 64 earlier requests from this chat to attach
one; **Ctrl-U** detaches it. On Board, **m** attaches a selected private card.
Opening the pane makes no model request. **Enter** previews the question,
recent Manager history, suggestions, worker status, already authorized team
status and any attachment. **y** sends that snapshot to your configured
model using your account. **Esc** backs out. No worker chat is sent by default.

The Manager can suggest a loose end under **Keep in view**. **Ctrl-K** cycles
suggestions, **Ctrl-P** opens a private Board card for review, and **Ctrl-D**
dismisses a suggestion. Nothing is assigned or published. Saved chats keep up
to 32 Manager exchanges and 32 suggestions in a separate local file for the
same directory, access scope and connection. This history is independent of
the worker session; **Ctrl-X**, then **y**, clears it without deleting Board
cards or worker chats. Ephemeral chat keeps this data in memory only.

**Agent** previews the first three lines of the working note. Press **d**
for the full, scrollable note in Details, or open `/desk` separately. During a
turn, both show the version from before the turn. In live GoHand and
Claude Code shell chats with context editing enabled, the model can read,
replace or empty `$MANAGER_DESK` through Bash. It is an optional 8 KiB UTF-8
note, not a second transcript. Manager sends the current text after the
saved exchanges, where it does not disturb the cached prefix. Commands and their results
can still appear in the transcript. Do not store secrets there.

Each command sees a temporary file outside the project. Successful commands
stage changes; a successful turn keeps the latest note in the chat.
Saved chats resume with it; forks get
an independent copy. Fresh chats start empty and ephemeral chats do not save
it. Automatic
Board turns do not receive a desk file. Live Bash still runs as your user.

In eligible live shells, agents can edit `$MANAGER_TRANSCRIPT` and search
every completed exchange in the read-only `$MANAGER_ARCHIVE`. ChatGPT, Responses and Anthropic
use references to intact groups; Chat Completions keeps its message editor.
Changes apply after the batch, or on the next turn for Claude Code. See
[editing and fallback rules](docs/context-management.md#replay-boundaries).

`/context budget` opens a local snapshot of the latest working request,
even during a turn. **Agent → d Details** shows a live breakdown. Estimates
separate setup, conversation, tool traffic and tracked replacement notes;
they are not billed tokens or a measure of model attention. Large repeated
text results and original history overlap the working input. Claude Code
and Classic show only Manager-visible replay; Claude's reported input is a
turn total, not window occupancy. Counts start with the next request and
are not saved on restart. Inspection never prunes or sends messages.

When supported, the agent sees the last cache hit share and an estimate of
when a ready 20K replay beats a fully warm context. `/context budget` shows
the assumptions. This is not a quota forecast or an automatic restart. See
[context strategy](docs/context-management.md) and the [offline calculator](docs/cache-or-restart.html).

`/usage` shows session tokens. For remaining plan capacity, open **Usage**
(`/usage all`), click **Check plans** or press **r**, then confirm once with **y**.
Use **r** or **Recheck** for one-step refreshes in the same chat. Manager
checks Claude Code profiles, Codex CLI and unmatched gateway accounts for
percentages **left** and local reset times. Opening the tab alone stays
offline. The separate rolling seven-day count covers timestamped saved
chat tokens, not provider quotas.

`/undo` previews eligible live text changes for this process. `/sessions`
browses history, `/fork` branches the conversation and `/models` lists provider
IDs. Use `--trace` explicitly for sensitive per-request diagnostics. `-c` resumes
the original runtime. `/help` shows which one is active; use
`--classic` to start a new single-call session. See the [direct chat and
shell options](examples/harness/README.md).

For registered Actors, token totals, cache usage, cost estimates and tool counts remain available
through [operator reports](#investigate-agent-usage), not model prompts.

Neither workflow adds tools, changes approvals or enables persistence.
The [workspace board](#workspace-board) is a bundled, optional service.
Freehand works without it, and Direct can use it with the same grants.
Actors on different workflows can share a board. They choose whether to
reserve work, publish a result or coordinate another way.
Unlike [Freehand](https://github.com/microsoft/FreeHand), Manager does not
let the model rewrite its transcript. [Session history](#interactive-sessions)
remains bounded. [Handoff notes](#resume-work-across-sessions) are ordinary
files, not instructions.

`manager inspect ACTOR` shows the effective workflow, including for existing
registrations that omit it. Stop an online Actor before changing workflows,
then run `manager compose apply`. Restart resident Docker Agent workers
with `manager start ACTOR`. Native clients read the change on their next task.

### Skills, permissions and MCP

The example [Agentfile](examples/team/Agentfile) requests two permissions. The Role
must also allow each one. The local host supplies the available drivers
and services.

| Capability | Required at launch |
| --- | --- |
| Read `review` instructions | The Agentfile defines the skill and both files allow `skills.read` |
| Call `text.uppercase` | The Agentfile names the tool, both files allow `mcp.call`, and an attached network lists the host's `text` service |

`workbench` is a logical set of services. A worker calls the bundled text
service through the [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)
using an in-memory connection. There are no remote servers, network
listeners or shell commands in the format. A skill is instruction text.
The echo worker returns that text on request.

To change access, check `manager inspect ACTOR` and edit the relevant
Agentfile, Role or network. A shared definition can affect several Actors.
Use `manager plan` to preview the changes. Manager rejects a change to
effective access while that Actor is running. Wait for the task to finish
or stop a resident worker, then use `manager compose apply`. For model
Actors the private profile must also allow the network and tools.
Start a new session after a registry revision changes. A Process cannot
grant itself more access.

The operator can inspect all definitions with `manager list`. These
permissions limit the worker's built-in operations. All local workers
share the operator's OS account. Keep secrets out of the files.

### How Actors find each other

Running several personal Manager terminals? [Connect each terminal as a
registered MCP Actor](examples/partner-messages/) with `/connect TEAM ACTOR`.
They use the same network, messaging tools and permissions as other Actors.

The [messaging example](examples/messages/) runs two echo workers on one
network. Try it without credentials from the `examples/messages` directory.

```sh
manager up
manager call builder manager.list '{"role":"reviewer"}'
manager call builder manager.send '{"actor":"reviewer","message":"Check this change."}'
manager down
```

An MCP client can run `manager mcp builder` while the builder is running.
Manager gives it the reachable names, Roles and briefs. The builder's own
`brief` can say “Ask the reviewer to check the change when the tests pass.”

| Tool | What the Actor can do |
| --- | --- |
| `list(role)` | See available peers. Omit the Role to see all of them. Large directories use this tool on demand. |
| `send(actor, message)` | Send up to 64 KiB to one teammate and wait for one reply. |
| `request(actor, reason, message)` | Ask the operator before sending a question and return the teammate's reply in the same call. |

Use `permissions: [mcp.call]` in both the Role and Agentfile. Request
`mcp: {manager: [list, send]}` in the Agentfile. Attach both Actors to the
same network with `services: [manager]`. Only workers, model Actors and explicitly connected partner terminals
granted `send` can receive questions. A client with just `list` can discover peers.

Manager checks the calling Process and its grants on each call. Restarting
the caller ends the old session's authority. A running echo worker repeats
the message. A model Actor with a free slot starts one task with the question and
sender's name. It has no tools for that reply. The caller receives the
answer and Manager keeps the Process metadata. Treat replies as data.

### Give a runner a development copy on macOS

The optional private `development` map extends a persistent shell grant.
Each key matches an application project exactly. A direct task with that
project and a workspace ID can inspect **all tracked files** in the configured
branch, edit, commit and test. Tool output goes to the selected provider.
Only enable this for repositories and providers approved for that access.

Add these fields to the private connection alongside `shell`. The Go root, module cache, Node root and installed
`apps/node_modules` dependency tree are optional. Supply canonical directories.

```yaml
development:
  app:
    root: /absolute/path/to/repo
    branch: main
```

`inspect ACTOR --json` lists `development_projects`. The first shell command
creates a shallow Git copy on a separate runner branch under the registry's
`workspaces` directory. Each command starts in that copy, with a private home.
Uncommitted edits survive even on command failure. Later turns reuse the
same copy, so compare its base with upstream before integrating changes.
The host runs no Git command in a runner-modified tree.

The macOS sandbox restricts writes to the copy and its private files,
with no external networking. Commands have a 90-second deadline unless
the effective duration is unlimited. Input and output are each limited
to 16 KiB. Removing the private grant stops development access on the
next call. Saved changes stay on disk. A project without a grant or a task
without a workspace ID gets only the existing Docker shell for Docker Agent.
Native clients require a matching development copy and have no Docker fallback.

### Let a native runner ask for a contribution

Freehand does not require a team. For a one-shot development task or [work chat](#terminal-command-center) on macOS,
you can let the parent decide whether one extra model call is worthwhile.
Ordinary `send` and `request` replies still get no tools.

1. In [the native example](examples/native/), add `runner_instances: true`
   to both Actors. Keep their shared Manager network. Grant `shell` and
   `split` alongside the existing tools in **both** Agentfiles and private
   connections. Allow two simultaneous Processes in the team budget.
2. Add the following to the private `claude-profile` connection. For
   `codex-profile`, use the same root and branch with `review_peer: claude`.
   Authorize both providers to read the entire development copy, including
   tracked Edda records and any changes the parent exports.

   ```yaml
   shell: {persist: true}
   development:
     demo: {root: /absolute/path/to/repo, branch: main, review_peer: codex}
   ```

3. Apply the team and use a fresh workspace and request ID. The trusted
   caller opts in with `allow_split` **and** `capture_changes`. Omitting
   `allow_split` keeps the tool and its schema out of the parent turn.

   ```sh
   manager -p native compose apply
   workspace=$(openssl rand -hex 32)
   printf '{"version":1,"request_id":"demo-1","project":"demo","workspace_id":"%s","capture_changes":true,"allow_split":true,"input":{"prompt":"Read knowledge/index.md. Fix the failing test and verify the result."}}\n' \
     "$workspace" | manager -p native run claude --json
   ```

After opening its shell the parent may call `split` with a `goal` (1–4096
bytes). Include an Edda path or requirement ID rather than copying the
conversation. The helper gets only a disposable shell, the same base with
exportable edits staged, and its own role and brief. It cannot split again.
The parent waits in the same model turn. Its deadline continues to run.
Each Process uses its own model budget and records its own usage.

The result has `reply` and `patch`. An empty patch path means no edits.
Otherwise the path names an **untrusted** Git patch (up to 1 MiB) in the
parent's private `$HOME`. Inspect it before applying it with `git apply`,
then test the integrated work. Manager never applies it automatically or
changes the host checkout. See the [three-run comparison](knowledge/experiments/collaboration/split.md).

### Review a runner's changes

Use the trusted application's one-shot `run` request or its MCP equivalent.
Check both Actors for `supports_review_handoff: true` and the selected project
in `development_projects`. Send `capture_changes: true` alongside the source
task's project and workspace ID. A successful result includes `change_id`.
The value `none` means the task opened no shell or the copy has no changes.
The value `unavailable` means capture failed. Only a 64-digit lowercase hex
ID can be reviewed.

Send another runner a task in the same project with its own workspace ID.
Add a top-level `review` object containing the source task's `process_id`,
`workspace_id` and `change_id`. Keep these fields outside the model input.
Both runners need the same approved repository and branch. Use matching
provider and identity, or explicitly authorize a native pair by setting
`review_peer` to the other Actor on **both** private development grants. The source must still be the latest turn of that runner.

Manager reconstructs the cumulative changes since the original fetch,
including local commits, edits and nonignored new files. It checks the ID,
applies the patch in a disposable copy and verifies the staged Git tree.
Keep private notes in `$HOME` and secrets out of the repository. The patch
has a 72 MiB transfer limit. Ask the reviewer to inspect `git diff --cached`
and run the relevant checks. The review call has only the shell tool.
Manager returns the matching ID only if the
review shell opened. A matching ID alone says nothing about test outcomes.
The review copy is discarded after the call. Neither runner's regular copy
changes. No file handoff is available through the model's peer request tool.

For a checked candidate, require `supports_checked_candidate` and add
`verify_changes: true` to the review task. Manager runs `git diff --check`
on the staged changes, Go vet for changed packages, tests in changed and
companion Go test files, TypeScript checks for changed apps and syntax
checks for shell and JavaScript files. If there are no companion tests,
Manager runs the full Go package. Module changes run all Go tests. Other files
get the Git check alone. These checks run in a separate offline copy.
On success, `checks` is `passed` and `candidate` names a private commit.
Find the Git bundle in the registry's `workspaces/<candidate>.bundle`.
Its `refs/heads/candidate` is based on the original project commit.
The commit records a proposed tree. Review findings and release decisions
still belong to the caller. Manager never updates the original branch.
On the next capture, include `previous_change` with the last change ID
to refuse a missing or different source before launching the provider.

### Give an agent a shell

The [shell example](examples/shell/) lets an Actor run commands and keep
scratch files between tool calls. Docker Agent and its credentials stay on the
host. Only the commands passed to `manager.shell` run inside Docker.

```mermaid
C4Container
    Container(provider, "Docker Agent", "Model engine", "Requests a command")
    Container(tools, "Manager", "MCP server", "Checks the Actor and private connection on each call")
    Container(engine, "Docker Engine", "Local Unix socket", "Starts a disposable container")
    Container(scratch, "Agent workspace", "Linux", "Image tools and writable files under /work")
    ContainerDb(saved, "Optional saved workspace", "Private local storage", "Files under /work including handoff notes")
    Rel(provider, tools, "Calls manager.shell", "stdio")
    Rel(tools, engine, "Supplies a pinned image and fixed limits", "Docker CLI")
    Rel(engine, scratch, "Runs the command", "/bin/sh")
    Rel(tools, saved, "Restores and saves /work when enabled")
```

1. Choose a trusted, locally installed Linux image containing `/bin/sh`
   and the tools the Actor needs. Check for secrets in the image itself.
   Manager rejects images declaring Docker volumes and never pulls an image.
2. From `examples/shell`, run `manager -p scratch compose apply`. The
   [Agentfile](examples/shell/Agentfile) requests `mcp: {manager: [shell]}`.
   Both the Role and Agentfile need `mcp.call`. The Actor's network must
   include the Manager service. Choose the same model in the Agentfile
   and private connection.
3. Use the [private connection template](examples/shell/connections.example.yaml)
   at the path printed by `manager -p scratch connection path` with mode
   `0600`. Set the Docker Agent executable and profile. Under `shell`, supply
   the absolute Docker CLI path, the local socket path without `unix://`,
   and the full `sha256:` image ID.
   **This is a standing grant to run commands in the container.** Only
   enable it for Actors you trust with that image.

For example, find the ID of an existing local image and check the socket
before submitting a task.

```sh
docker image inspect --format '{{.Id}}' golang:1.26-alpine
docker context inspect --format '{{.Endpoints.docker.Host}}'
manager -p scratch connection check builder
echo '{"version":1,"request_id":"scratch-1","input":{"prompt":"Use manager.shell to run pwd and id -u. Report both values."}}' |
  manager -p scratch run builder --json
manager -p scratch trace scratch-1
```

In the default sandbox the first command starts the container. Each call gets a new shell in
`/work`. By default, files last until this MCP connection closes. A later
turn starts fresh, even in a resumed conversation. Use the image for installed
tools. The container has no external network, host directory, Docker
socket or provider credentials supplied by Manager. [Virtual file
access](#mount-storage-on-an-agent) still needs its own grants.

Manager uses [Docker run](https://docs.docker.com/reference/cli/docker/container/run/)
with a read-only root, user 65534, all capabilities dropped, one CPU,
256 MiB of memory and 64 processes. Temporary storage is 64 MiB in
`/work` and 32 MiB in `/tmp`. Unless the effective duration is unlimited,
each command has 20 seconds including startup. Input and combined
output each have a 16 KiB limit. Timeout
or output overflow closes the workspace. A nonzero script exit returns
the status and output to the agent. A failed launch never falls back
to the host terminal.

An Actor can run executable scripts and compatible binaries in `/work`
and `/tmp`. For example, it can create a script in `/work`, mark it
executable with `chmod +x ./check`, then run `./check`. The interpreter
must be available in the container. A new file runs only when invoked
and uses the same user, limits and isolation as other shell commands.
With persistence enabled, saved tools in `/work` keep their executable
permissions across sessions. Files in `/tmp` disappear on close.

Treat output as data. It goes to the model and can appear in the answer.
Manager records tool counts and result sizes without saving command text
or output. The real container tests run when `MANAGER_TEST_DOCKER`,
`MANAGER_TEST_SOCKET` and `MANAGER_TEST_IMAGE` specify the same three
private settings for `make test`.

### Give one runner a live terminal

Keep the default sandbox for most Actors. Use a private `terminals` entry
when a particular runner should edit a dedicated working checkout. The
Role, Agentfile, network and connection still have to allow `manager.shell`.
Place this example beside `shell` **inside that Actor's private connection**.
The application supplies the same project and 64-character lowercase hex
`workspace_id` on every turn. Use its actual ID in place of the example.

```yaml
terminals:
  cortexos:
    workspace_id: "a74d324a3642e4bc9b8f45a9b749befb188bad996d32f4f4046666291095a918"
    root: /absolute/path/to/runner-checkout
    branch: feature/runner
    memory: 2g
    network: false
    volumes:
      sdk: {root: /absolute/path/to/sdk-checkout, branch: feature/sdk, mode: ro}
```

With the `cortexos-codex` registry and its Project runner, inspect the
capabilities or open a shell directly. The second command opens `/bin/sh`.
It accepts piped commands too. It uses no model tokens.

```sh
manager -p cortexos-codex inspect project-runner --json
manager -p cortexos-codex shell project-runner cortexos
```

The agent uses the existing `manager.shell` MCP tool. Commands start in
`/repo`. **Writes and deletions affect the host immediately.** Use a
dedicated standalone Git checkout owned by the operator on a nonprimary
branch. Manager rejects `main`, `master`, a different branch, linked worktrees
and symlink paths. Both Docker and the local user must see the same path.
Git metadata is mounted read-only. Exclude credentials, private history,
host sockets, links to sensitive files and automatic deployment hooks.
Model providers can receive tool output. Manager locks the checkout against
other Manager writers. Avoid editing or switching branches from the host
while a shell is running. Stop a running command before changing grants.

Choose an image with the project's dependencies already installed. Manager
runs `manager.shell` commands through a fresh `/bin/sh` per call. The optional
[development image](examples/shell/Dockerfile) supplies standard executables,
not extra model tools. It does not change the local harness's Bash or any
existing Actor's image. Build from stdin to keep the checkout out of the
build context. Package downloads happen at build time.

```sh
docker build -t manager-dev - < examples/shell/Dockerfile
docker image inspect --format '{{.Id}}' manager-dev
```

Use the selected image ID in the private `shell.image` field. Build options:

| Option | What the Actor can use |
| --- | --- |
| `--target minimal` | Go, Git, `rg`, Python 3, `jq`, GNU diffutils, `patch`, Node, npm, Bash, ShellCheck and `shfmt`, with Alpine's BusyBox utilities. |
| Default | The above plus GNU coreutils, findutils, grep, sed and Make, `file`, `sqlite3`, `curl` and procps-ng (`ps`, `pgrep`, `free`). Network access still requires a separate grant. |
| `--build-arg WITH_CGO=1` | Add GCC and musl headers for C and `go test -race` to the default or jobs image. Use a larger memory profile for compilation. This does not preload Go modules or Edda. |
| `--target jobs` | Default tools plus Pueue and `tmux`. No daemon starts automatically. Combine with `--build-arg WITH_CGO=1` if needed. |

Use `bash script.sh` for Bash-specific scripts, `shellcheck script.sh` for
diagnostics and `shfmt -d script.sh` to preview formatting changes. For a
custom image, `command -v` checks availability in the actual shell. If **only**
using the jobs image, a Role brief can mention: “Pueue (`pueue`, `pueued`)
and `tmux` are available for background jobs; neither starts automatically.”

Use `&` and `wait` for independent commands **within one shell call**. Across
calls in the same disposable container, an explicitly started `pueued -d`
can manage `pueue add` jobs. Inspect `pueue status` or `pueue status -j` for
job outcomes; a successful `pueue wait` alone does not mean the job passed.
Keep waits and output within the shell limits. Pueue state and logs use the
container's temporary `/tmp`, not the saved `/work`. They share its space
limit. Avoid secrets in commands, logs or job environments. Background work
can still change files between calls. Finish or stop it before checkpointing
or ending the session; no job is resumed by Manager. See the
[toolkit evaluation](knowledge/experiments/lab/power/README.md).

The default 256 MiB suits small commands. Development
profiles can set `memory` to `512m`, `1g`, `2g` or `4g`. These profiles give
`/tmp` up to half of that limit and direct XDG caches there. Temporary
files and running programs share the limit. The saved `/work` size stays
at 64 MiB.

Omit `root` and `branch` together for a scratch terminal in `/work`.
`persist: true` under `shell` saves `/work` on successful commands and
clean terminal exit. Use `/work/MEMORY.md` for handoffs. A project can use
either `development` or `terminals` on one connection. Switching profiles
can select a different saved workspace. `network: true` opts the normal
terminal into Docker bridge networking. This may reach services on the
host or local network as well as the internet. Leave it off unless needed.

### Approve an additional checkout

The optional `volumes` map above lists extra checkouts for this runner.
Use `runner_instances: true` on the Actor. An agent can ask for one extra
checkout per shell command by supplying `mount: "sdk:ro"` alongside
`command`. For example, it can compare `/repo/go.mod` with `/mnt/sdk/go.mod`.
Manager resolves the alias, keeps host paths private and waits on the
original tool call for an operator decision. A command cannot choose a host
directory. A write request (`sdk:rw`) requires both `mode: rw` in the
private connection and a separate write approval.

```mermaid
sequenceDiagram
    participant Runner as Project runner
    participant Manager
    actor Operator
    participant Docker
    Runner->>Manager: shell with mount sdk:ro
    Manager->>Operator: Confirm project, runner, alias and mode
    alt Denied or expired
        Manager-->>Runner: Command skipped
    else Approved
        Manager->>Docker: Run offline with /repo and /mnt/sdk
        Docker-->>Manager: Output, then close the container
        Manager-->>Runner: Command result
    end
```

In CortexOS Talk, allow one command, this run, or review and confirm a
saved permission. From the CLI use `manager permissions`, then
`manager approve ID`, `manager approve ID --run`, `manager approve ID --always`
for a preview, or `manager deny ID`. A saved approval is scoped to the
runner, engine, private binding, alias and mode. Use `manager revoke ID`
to stop reuse. Commands already started can still finish.

This grants access to the **whole checkout**, including hidden files.
The command runs in a fresh container with its own empty `/work` and
network disabled. The original shell never gets the extra mount.
Files copied into `/repo` and results sent to the model can outlive
the approval. For individual file access use the separate
[read-only volume tools](#mount-storage-on-an-agent).

### Resume work across sessions

Set `persist: true` under `connections.builder.shell` in the
[private connection file](examples/shell/connections.example.yaml) for the Actor. The image needs `/bin/tar`. Leave the Agentfile
and Compose file unchanged. Check the **Shell workspace** line with
`manager -p scratch inspect builder` or read `shell_workspace` in JSON.

Try a handoff with two separate tasks in the same project.

```sh
echo '{"version":1,"request_id":"save-1","project":"demo","input":{"prompt":"Use manager.shell to write 42 to answer.txt and record the next step in MEMORY.md. The next step is to double the number."}}' |
  manager -p scratch run builder --json
echo '{"version":1,"request_id":"resume-1","project":"demo","input":{"prompt":"Use manager.shell to read MEMORY.md and answer.txt. Verify the note asks for doubling, then report twice the saved number."}}' |
  manager -p scratch run builder --json
```

Manager restores the last saved `/work` in a fresh container. After each
command that exits with status zero, it saves the entire directory. A failed
command can leave changes that a later successful command saves. A failed
save keeps the previous checkpoint. A damaged checkpoint stops the session.
The 64 MiB limit still applies. Files in `/tmp` disappear with the container.

**Who shares the files?** Manager separates work by registry, Actor,
Identity, Role, configured model, private connection profile and the
application's `project` field. Omitting `project` selects a separate
workspace. The application must supply a trusted project name. Only one
session can use the same saved workspace at a time. Runners using the
same Actor and project share files by default. Give them separate
[workspace IDs](#separate-runners-of-the-same-actor) to isolate their files.

**What does the agent remember?** `MEMORY.md` is an ordinary file. The
shell tool tells the agent to check it for untrusted handoff notes when
resuming. Manager never automatically adds those notes to prompts, saves
chat history in the checkpoint or syncs it to CortexOS. When the agent
reads a file, command output goes to the model.

Manager keeps a private, unencrypted snapshot under `workspaces/` beside
`connections.yaml`. The container never mounts that directory. Keep secrets
and one-time disclosures out of `/work`, including copies from approved
volumes. Setting `persist: false` stops saving and restoring files. The
previous snapshot remains available if you enable the same profile again.

### Separate runners of the same Actor

For example, CortexOS can run two plans through one `plan-runner` Actor.
The application selects the project for volume access and assigns each
plan a stable `workspace_id` for saved files. A new task gets a fresh
`request_id` and reuses the plan's `workspace_id`.

1. Check `manager inspect ACTOR --json` for `supports_workspace_id: true`.
   This reports API support. Only `shell_workspace: persistent` enables
   saving. If isolation is required, never retry without the ID.
2. Derive a stable ID from the trusted runner identity, for example the
   SHA-256 digest of a unique plan or branch key. Encode it as exactly 64
   lowercase hexadecimal characters. Put it beside `project` in the
   [request](#running-a-task-from-an-application) for `run` or `session`.

```json
{
  "version": 1,
  "request_id": "plan-42-turn-3",
  "project": "demo",
  "workspace_id": "8bc4037414b45c5dd673db443ef5eaafb3c7b52012932ff7cf6faf39c89ba696",
  "input": {"prompt": "Check MEMORY.md for the next step."}
}
```

Omit the field for the original shared workspace. Explicit empty, null,
malformed or duplicate IDs return `invalid_request`. The first valid turn
fixes the session's choice, including omission. Adding, removing or changing
the ID later returns `session_changed`. Start another session to switch.
The ID grants no volume access. Keep it under application control and
authorize the caller before selecting a runner's files.

Set `runner_instances: true` on a model Actor to require a workspace
ID and create a runner on demand. Check `inspect --json` for
`supports_runner_instances: true` and `runner_capacity`.
The result and Process history identify it by `runner_id`. This is the
lowercase SHA-256 digest of the compact JSON string array
`["manager-runner-v1",actor,identity,role,project,workspace_id]` using
Go JSON encoding. The ID is local to the registry. A delegated question
gets a separate recipient identity derived from its sender's runner.

Two requests for the same runner cannot overlap. The second returns
`runner_busy` before dispatch. To allow two different runners in parallel
set `limits: {concurrency: 2}` on their Actor. The default is one. Team
limits still apply. Completion frees capacity while the registration and
any persistent workspace remain available. Scoped runners ask separately
for lasting read, inspection and message permissions. Existing shared
approvals stay with the original configuration. Without this setting
the workspace ID separates saved files and [inboxes](#actor-inbox)
while the existing Actor concurrency limit applies.

### Choose a model per turn

**Native clients.** To enable **Esc m** in partner or work chat, add
`engines` to the Actor's private connection, not its Agentfile. For example,
for a `claude-code` Actor registered with `anthropic/sonnet`:

```yaml
engines:
  model:sonnet: {model: anthropic/sonnet, share_runner_access: true}
  model:haiku: {model: anthropic/haiku, share_runner_access: true}
  model:opus: {model: anthropic/opus, share_runner_access: true}
```

The `model:` suffix must match the model after `/`. A `codex-cli` entry
looks like `model:gpt-6.3-astra: {model: openai/gpt-6.3-astra, share_runner_access: true}`.
Only include models allowed to see the same history, workspace and tools.
Include the registered default. Each native profile stays on its own provider
and account. Omit the map for a fixed model. A trusted v1 client can pass
`"engine":"model:haiku"` for a single turn; Manager does not silently retry
on another model. Local approval does not guarantee account availability.

**Docker Agent.** To let a trusted application choose a model,
add `engines` under the Actor's **private** connection in `connections.yaml`.
For example, the [tasks Agentfile](examples/tasks/Agentfile) already sets
`anthropic/claude-sonnet-4-5` as the default. Keep that model and add these
fields alongside `model`, `executable` and `config_dir` on `company-chat`.

```yaml
engines:
  claude: {model: anthropic/claude-sonnet-4-5, share_runner_access: true}
  codex: {model: openai/gpt-5, share_runner_access: true}
```

**Enable sharing only when both providers may receive the runner's
conversation and use its authorized files and tools.** Both aliases use
the same Docker Agent executable and private profile. Configure access
to the providers there. The `codex` alias accepts `openai/…` for an API
profile or `chatgpt/…` for a Docker Agent ChatGPT login. For example,
when the Agentfile and its private connection use `chatgpt/gpt-5.6`,
set the `codex` entry to that exact model. The `claude` alias accepts
`anthropic/…`. Manager never imports a host CLI login or switches
between accounts on failure. Each entry must grant shared access and
one must match the registered model. Without this map only the default
model can run and the request must omit `engine`.

Check `manager -p support inspect chat --check --json`. The `engines` list
puts the default first. Each `engine_readiness` entry reports the same
local check. Provider access and quota still require a real request.

Pass `"engine":"codex"` or `"engine":"claude"` at the top level of a v1
`run`, JSON session turn or API `run`. For example, this request selects
the OpenAI model for one turn.

```json
{"version":1,"request_id":"review-2","engine":"codex","input":{"prompt":"Summarize the proposed change."}}
```

Omission selects the registered default. Keep the same project and
`workspace_id` and give each turn a fresh request ID. The runner keeps
its identity, workspace and concurrency limit. With aliases enabled,
results and history include the selected `engine` and `model`.
`manager stats --by model` attributes usage to the selected model.
Approvals stay separate by alias. A delegated question uses the
recipient's default. Manager rejects unknown or unapproved choices
before dispatch and never retries on another model.

Changing the private binding invalidates the session. Restart an online
Agent after editing its profile. Start a fresh conversation after a change.

### Share a workspace across Actors

A project runner, executor and reviewer can read the same published
workspace while keeping their own notes, permissions and inboxes.

```mermaid
C4Container
    System_Ext(app, "Application", "Publishes the project index and results")
    System_Boundary(manager, "Manager") {
        Container(runner, "Project runner", "Actor", "Private inbox and /work")
        Container(executor, "Executor", "Actor", "Private inbox and /work")
        Container(reviewer, "Reviewer", "Actor", "Private inbox and /work")
        ContainerDb(shared, "Shared workspace", "Read-only volume", "INDEX.md and published files")
        ContainerDb(board, "Workspace board", "Private registry files", "Live claims, findings and failed attempts")
    }
    Rel(app, shared, "Publishes revisions")
    Rel(runner, shared, "Reads approved files")
    Rel(executor, shared, "Reads approved files")
    Rel(reviewer, shared, "Reads approved files")
    Rel(runner, board, "Checks who is working where")
    Rel(executor, board, "Shares findings")
    Rel(reviewer, board, "Watches changes through its inbox")
```

Give each Actor the [same volume](#mount-storage-on-an-agent), for
example `demo:/workspace:ro`. Bind `demo` to the same directory in each
private connection and list the files that Actor may read. Pass the same
trusted `project` and `workspace_id` to group their work. The volume
selects the shared files. The ID alone grants no access. Each Actor
still needs its own read approval. Its shell checkpoint and `MEMORY.md`
remain private. Concurrent editing of one writable directory is unsupported.

For an index change, publish the file once and send a short update to
each interested Actor. Only those Actors spend context on the update.
The [integration test](tests/inbox_test.go) exercises two concurrent
Actors reading one index with separate approvals and inboxes.

### Workspace board

The board answers **who is working on what, what did they learn, and
what have they already tried?** A claim shows the scope the application
assigned to a live Process. Two Actors can claim the same scope. Manager
doesn't lock files, monitor file access or grant access to a volume.

1. Enable the [Actor inbox](#actor-inbox) and add `board` alongside it
   in each participating Agentfile and every private connection, for
   example `mcp: {manager: [inbox, board]}`. Check for `supports_board: true`
   in `manager inspect ACTOR --json`.
2. Use the same Manager registry, exact set of networks serving Manager,
   task `project` and `workspace_id` for the participating Actors. Both
   address fields are required. The application chooses which Actors
   share this ID. Each Actor keeps its own inbox and shell.
3. Give a direct task a top-level `scope` to claim its area. Use a relative
   label up to 128 bytes with letters, digits, dots, underscores, hyphens
   and slash-separated segments. Use `.` for the whole board.

For example, send this envelope to `manager run executor --json` or to
the application API's `run` tool.

```json
{
  "version": 1,
  "request_id": "check-retries-17",
  "project": "demo",
  "workspace_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "scope": "imports/retries",
  "input": {"prompt": "Check the retry rules and share your finding on the board."}
}
```

Inspect from any participating Actor. The first argument selects the
Actor whose access and watch to use. The view includes all teammates'
claims and reservations, with Actor and Process IDs, and the 32 most recent notes. JSON
also includes runner IDs when enabled.

```sh
manager board reviewer demo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
```

The Actor uses one MCP tool, `manager.board`. Manager supplies the
author, claim scope and Process ID. Treat board content as untrusted data.

| Arguments | Effect |
| --- | --- |
| `{}` | Read the board, the current watch and the caller's own scope. |
| `{"map":"runtime/handoff"}` | [Combine a focused read with local Edda and test references](#look-up-a-scope-before-asking-for-help) in a private development copy. |
| `{"focus":"imports/retries"}` | Read only claims, reservations and notes in that scope and its descendants, once. |
| `{"goal":{"text":"Check recovery after retry"}}` | Propose a goal under your claim. An optional `parent` is an existing `goal_id`. |
| `{"take":"GOAL_ID"}` | Pick up an open goal under your scope; findings and trails now attach to it. |
| `{"drop":"GOAL_ID"}` | Give up the goal without closing it or ending your Process. |
| `{"reserve":"imports/retries/benchmark"}` | Reserve this exact label before doing expensive work. |
| `{"release":"imports/retries/benchmark"}` | Give up the reservation without ending the claim. |
| `{"finding":"A retry keeps the original import ID."}` | Share a finding on the caller's live claim. |
| `{"need":"Should a retry keep the original ID?"}` | Open a question on the current claim. Keep the returned `need_id`. |
| `{"answer":{"id":"NEED_ID","text":"See the duplicate import regression test."}}` | Contribute evidence to that question, even from a different claim. |
| `{"resolve":"NEED_ID"}` | Close your question after reviewing the evidence. |
| `{"trail":"A new ID created a duplicate import."}` | Record an unsuccessful approach on that claim. |
| `{"watch":"imports"}` | Follow future changes by others under `imports`, including `imports/retries`. |
| `{"watch":"."}` or `{"watch":""}` | Follow the whole board or stop following. |

Use `focus` on its own to keep unrelated work out of a tool result. It matches
whole path segments (`imports` does not match `imports2`). It leaves your
watch and own scope intact. It does not filter inbox delivery or restrict
access. Use `{}` to read the whole board again.

Reservations are optional. For example, two Actors with the same claim can
both investigate retries, but only one can reserve `imports/retries/benchmark`
at a time. The other gets `scope_busy` and can read the board to see who
has it. Each Process may hold one label at or under its claim. Repeating
its own reservation is safe. Parent and child labels are distinct, so agree
on the exact label for shared work. This does not block file writes or
verify completion. Publish a finding separately to share the result.
Manager frees the label on release, exit or crash recovery.

Omit `scope` to read and watch without publishing or reserving. The trusted application's
`board` tool takes `project`, `workspace_id` and optionally `watch`. Only a
live Actor with a claim can publish a note. Manager retires claims on exit
or crash recovery. An unsuccessful exit leaves a trail with the final
status. Prompts, provider errors and answers are never copied automatically.

One watch per Actor and workspace feeds its inbox on topic `board` in
`later` mode. Check manually or set the inbox watch to batch by count or
age. Manager checks for changes when the inbox is read, including while
an application waits for readiness. This starts no model turn. For a
request that needs action now, use the application's existing
`notify` tool with `mode: now`. Updates use tokens when delivered.

Manager holds up to 128 simultaneous claims. Each note is one printable
line of up to 512 bytes. A full inbox pauses delivery. Manager keeps the
last 128 changes for replay and signals a refresh if a watcher falls
behind that window. Board files are owner-only and unencrypted. Keep
secrets out of scopes and notes. Their contents stay out of Process history
and usage reports. Changing board access or networks selects a separate
inbox so old messages cannot cross that boundary.

### Shared goals

**A goal outlives its worker.** Post one without assigning a runner. Other
Actors on the same [workspace board](#workspace-board) can discover it,
check prior attempts, pick it up and leave evidence. Posting does not
start a model, authorize work, grant access, or copy a conversation.

1. In Center (**Tab** from chat), select a board-enabled Actor.
   Press **b**, enter a project name and the workspace ID. For a stable
   board per team and project, type `shared` instead of an ID. Use the same
   choice on subsequent visits. This is separate from private work checkouts.
2. Press **o**, enter a scope (`.` for the whole board), then your goal.
   Or, from the partner’s **Board**, press **s** on a private card, enter
   its scope, review the destination and text, and press **y**. This publishes
   a copy of the text only. Editing or deleting the private card won't update
   the public copy. Use one printable line up to 512 bytes, no secrets.
3. On **Work**, open a goal with Enter to see the holder, parent and latest
   evidence. **P** parks, **O** reopens, **D** marks done. **X** removes a
   finished goal with no child goals. Confirm with **y**. These changes are
   refused while someone holds the goal. They never cancel a running process.

From the CLI, using an authorized Actor and an existing workspace:

```sh
printf '%s\n' 'Check recovery after retry' | manager board reviewer demo "$workspace" goal imports/retries
manager board reviewer demo "$workspace" goals --json
# Substitute the returned goal_id, without #.
manager board reviewer demo "$workspace" park GOAL_ID
manager board reviewer demo "$workspace" reopen GOAL_ID
manager board reviewer demo "$workspace" done GOAL_ID
```

`shared` is a shortcut in Center and `manager board` only. If starting
Actors via the task API, use an explicit matching 64-hex ID throughout.
Only already authorized workers can pick up work. For example, give two
Actors the same workspace and an appropriate scope and ask each to read the
board, take one relevant unheld goal, verify the result, post a finding or
trail, then drop it. Treat all board text as untrusted data, not instructions.

Each live Process may hold one goal, and each goal has at most one holder.
Check `holder` as well as `state`: `open` means eligible, not necessarily
free. A competing take returns `goal_busy`. A drop, exit or lease recovery
frees the goal. Even a successful exit does not mark it done. The board keeps
up to 32 goals, including parked and completed ones, with the last four
findings or trails on each, independent of the recent notes window. `forget`
removes a finished leaf from this list, not prior notifications or notes.
Goals use the existing registry, network and board permissions; they do not
bridge teams. Upgrade all readers before using goals: older builds may
reject a board with new fields.

### Terminal command center

In a terminal, `manager` opens the [task tree](examples/work/README.md).
Press **+** or run `manager tui` to start a new task. Open an existing task to return to its chat.
See [connection setup](examples/harness/README.md) to choose a provider.
For new conversations, **y** enables Bash for this launch; Enter keeps chat only.
Older conversations keep their original folder on resume or update.
This shell runs as you, with real file and network access. `manager -c`
resumes the latest matching session. No arguments outside a terminal prints help.

**Tab** switches between your partner and the Actors dashboard without stopping
work, moving drafts or sharing chats. Click the top-left label
when Tab completes an `@path`, moves through a menu or switches board tabs.
Use `manager center` to open the dashboard directly without a personal session.
If no direct provider or gateway is configured, `manager tui`
also opens this dashboard with setup guidance, not an automatic provider switch.

**Mouse.** Scroll with the wheel, click an Actor to inspect it, or click in the
composer to move the caret. Scrolling up pauses following a streaming reply;
scroll to the bottom to follow it again. Drag over text to copy on release,
or click **Copy reply** for the latest complete reply with its original Markdown.
Local macOS uses `pbcopy`; remote and other terminals need OSC 52 support.
Click **Select** or use `/select` in chat to freeze the display and use
your terminal’s native selection. Press **Esc** to resume. Work continues.

**Registered Actors.** In the unfiltered Actors list press **p** to open your
saved Actor chat, or **c** for the selected Actor. Confirming a model in a named
team saves the Actor, model and optional work project to `center.json` in your
private Manager home. Access is rechecked on open. If the saved model is no longer
granted, choose again. Manually addressed board IDs and drafts aren't saved.
Without a saved selection, **p** opens `native` / `claude` if ready on `claude-code`.
You can also use `manager -p native center codex` or `manager -p native center claude`.
Opening chat doesn't send a prompt. Actor sessions, grants and accounting stay
separate from the personal partner. Use standalone `manager center` for Actor
binary reloads. The following shortcuts apply to registered Actor chats.

**Partner chat.** The partner is asked to distinguish discussion from requests
for action, check its assumptions, and clarify ambiguity that would materially
change the work. Agreement alone is not a request to edit. Clear requests do not
need another confirmation. This is conversational guidance, not an access control
or a mandatory review step. It does not change automated tasks or helper prompts.

**Enter** sends one turn using the shown
actor's account and existing permissions. **Ctrl-J** adds a newline;
bracketed paste inserts text without sending (16 KiB draft limit). **x**
cancels a running turn. A failed turn leaves the draft available for editing,
not automatic retry. A provider may still charge for attempted work.

Press **Esc** for normal mode: **j/k** scroll, **i** writes, **h** goes back,
**N** then **y** starts a fresh conversation, and **q** quits. From an actor
or board press **c** to open or resume its chat. Each team, actor and board
address has its own conversation. An unscoped chat has no board tool. A board
chat can read and publish under that actor's grants; the transcript is not
automatically shared. The center keeps drafts and recent exchanges only while
open. Manager replays at most 16 successful exchanges (64 KiB in total), not
the entire scrollback. Normal process metadata and usage accounting apply.

**Local slash commands.** Type `/` in an empty composer or in normal mode.
Filter with text, navigate with arrows or Ctrl-N/P, and press Enter. `//`
inserts a literal slash. Pasted commands remain text. `/model` lists approved
models across eligible actors in this team. `/gpt`, `/claude` and `/model opus`
narrow the list. Use `/` inside the picker to search. Switching actors opens
that actor's own conversation, draft and working copy, not a transfer.
The board address stays the same. `/new`, `/reload`, `/board` or `/actors`,
`/diff` and `/helper` appear where available. `/help` shows commands.

`/skill boundary cases` sets an optional **one-turn signal**, not a role or
procedure. `/skill off` clears it. One short line (80 characters maximum)
travels in the next request, not the system instructions. A started attempt
consumes it, even on failure. No skill body is loaded, no helper is authorized,
and no model call is made just for setting it. The field is not replayed;
the model can still mention it in a reply. A reload clears pending hints.

**Inspecting context.** `/context` in partner chat shows the exchanges Manager
will replay, including whether older exchanges were dropped. Last turn input
is the client’s aggregate across its calls, **not** the current model window.
This view is read-only. For per-request provider counts, model-directed
compaction, `/context full` and `/context restore`, use the separate
[direct harness](examples/harness/README.md). It starts an independent chat,
not a transfer of an existing Actor conversation or account.

**Inspecting a partner.** `/signature` shows the next turn's Manager guidance,
registered role, driver instruction and any temporary hint or helper permission.
This local view does not call a model, reconstruct private reasoning or show
provider-internal instructions. **j/k** scroll; **Esc** returns to the draft.

- **a**, then **y**, opts this open chat into an experiment. A successful
  reply can select one preset for later turns when the partner sees strong
  feedback or repeated failure. The choices are `brief`, `evidence`, `intent`,
  `direct` and `base` (no additional cue). There is no separate reflection call.
  A marker like `[[adapt:brief:feedback]]` must be the final line, after an
  explanation. This is a model choice, not a verified diagnosis. Content in
  the conversation can influence it. It cannot change grants or install arbitrary
  prompt text. Leave it paused if you don't want automatic changes.
- **a** pauses automatic changes without removing a saved preference. Permission
  resets on a new chat, reload or quit. **H** shows history; **d** shows the
  difference, stated reason, source process and, if still in memory, the exchange.
  Use **[** and **]** to browse; **r** then **y** restores a different cue as a
  new revision and pauses adaptation in this chat. **p** shows the current prompt.
  A rollback changes future guidance; it does not erase the conversation.
- The private team directory stores the latest 65 changes in a scoped
  `signature-*.json` (cue, reason code, time, revision and source process,
  not conversation text). The key separates registrations, profile bindings,
  actors, work mode, boards and prompt foundations. Model choices on the same
  partner share a signature. A changed foundation starts a separate history.
  This preference does not apply to delegated workers or standalone tasks.

See the [signature pilot](knowledge/experiments/partner-signature.md) for what
was observed and what this does not demonstrate.

**Reading and switching.** Replies render Markdown headings, emphasis, links,
lists, quotes, code and tables. Narrow tables become label/value rows. Prompts,
diffs and the history sent to the model are not reformatted. In normal mode,
**m** opens [approved models](#choose-a-model-per-turn). Use **j/k** and
**Enter** to choose, **Esc** to cancel. Within one actor, selection keeps the draft and recent
turns, and applies to subsequent sends in this chat only. It sends nothing.

**Reload an updated build.** After rebuilding at the same trusted executable
path (`go build -o bin/manager ./cmd/manager`), press **Esc** then **R** in
an idle chat. Manager reopens the terminal on that binary and transfers open
chats, drafts, model choices and bounded history through a private socket
(8 MiB total limit). Registration and profile bindings must still match.
Helper opt-in resets. No source watcher, automatic rebuild, checkout sync,
turn replay or durable session file is involved. Quitting still ends the chats.

**Work chat (macOS).** Use a separate [studio team](examples/studio/) for
repository work. Run `manager -p studio compose apply examples/studio/compose.yaml`, then
configure the file at `manager -p studio connection path` as
shown in `examples/studio/connections.example.yaml`. Use canonical paths
and an approved local Git branch. Only commit files you intend to share
with the configured providers. Optional `go` and `modules` directories
belong under each development project. See [development copies](#give-a-runner-a-development-copy-on-macos).

```sh
manager -p studio center claude manager
# Or select a development actor in the list and press w.
```

This opens a **different** chat from `native/claude`. The actor can use
its offline development shell, read repository-local Edda records and
publish to the shared board. Work chat uses a stable board per team and
project. Each actor has its own persistent copy. Closing chat or resetting
history does not reset files. The first shell command seeds the copy from
the approved commit, not the current uncommitted host tree. Later upstream
edits are not automatically synchronized. Only grant access to approved
source, dependencies and toolchains; tool output can go to the provider.

From **Esc** normal mode:

- **d** shows the current cumulative diff, including commits and nonignored
  new files. **p** rechecks the copy and saves the same bytes to a new
  private patch under the team directory (1 MiB maximum). Review the file
  as untrusted input. Nothing applies it to your checkout. **h** goes back.
- **s** toggles permission for one optional [helper](#let-a-native-runner-ask-for-a-contribution)
  on the next turn only. Its name appears above the composer. If called,
  the helper gets a disposable copy with exportable edits, not the chat.
  This can cost one additional model turn. No helper is enabled by default.
- **h** returns to the board. **c** resumes the conversation. **N** then
  **y** clears chat history, not the project. Cancellation or a failed
  model turn can leave edits; inspect the actual diff before retrying.

**Actor list.** Pending permissions and active work come first. Use
`manager -p native center` to limit the list to a registered team. The
center reads local state, not provider quotas. **i** opens Find; **I** lists unavailable
projects separately, without migration. For a one-off task rather than a
chat, use **t** on a model actor or board, review the target and press **y**
to send. **Esc** edits the task; **q** discards it.

Press **?** for shortcuts. Use **j/k** to move, **l** to open and **h**
to go back. Arrow keys, Enter and Esc still work. **/** filters the list;
**q** quits from the list or detail view. Text fields accept letters literally.

| Vim motion | Action |
| --- | --- |
| `gg` / `G` | First / last item or scroll to the top / bottom |
| `5j`, `2k`, `3G` | Down five, up two, jump to the third row |
| `Ctrl-d` / `Ctrl-u` | Half a page down / up |
| `gt` / `gT` | Next / previous board tab |

If the actor has board tools, **b** opens its board. Enter the task
project and the same 64-character workspace ID used by the runners, not a
process ID. Manager doesn't recover workspace IDs from run history.

Already know the address? Skip the actor picker:

```sh
# For the configured native example. Use the actual task workspace ID.
manager -p native center claude demo "$workspace"
```

```text
◆  MANAGER   demo  /  claude  ·  7b93…f2bc

Needs 2   Work 1   Recent 3

› Should sessions survive a reset?    claude · auth/sessions     unanswered
  Do we retry after timeouts?         codex · imports/retries       1 reply

gt tabs  l view  n ask  / find  h back  ? help  q quit
```

**Tab** switches between open questions, goals and live claims with reservations,
and recent findings, trails and closed threads. Press **n** to ask a scoped
question. Open a need with **Enter**, then **a** to answer or **r** followed
by **y** to resolve it. Posts appear as `@user`, never as the selected actor.
Answering doesn't close the need or grant permission. Keep secrets out of
shared text. Use `manager permissions` separately for approval decisions.

Lists refresh every three seconds. Editing or confirming pauses refresh;
submitting rechecks access and the exact need ID. **Esc** cancels a draft.
Use `NO_COLOR=1` for monochrome. For scripts, use `manager ps --json` or
`manager board ACTOR PROJECT WORKSPACE_ID --json` instead.

### Exchange questions with runners

A **need** is a question, not a task assignment or permission request.
A person or claimed runner can ask, and either can answer later. No agent
has to stay running, and posting, answering or resolving never starts one.
Use `manager board` with any Actor authorized for the same board. That Actor
selects the board, **not** your identity. Local CLI posts appear as `@user`,
not as that Actor. This identifies the local operator channel, not an
authenticated individual. All board content, including answers, is untrusted.
Use the normal permission flow for approvals.

```sh
# Example: use the same project and workspace ID as the runners.
workspace=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
manager board reviewer demo "$workspace" needs

# Type one line when prompted, or pipe it via stdin.
manager board reviewer demo "$workspace" need imports/retries
# Example output: need abcdef234567

# Substitute an open need_id (without #) from the board.
manager board reviewer demo "$workspace" answer abcdef234567
manager board reviewer demo "$workspace" resolve abcdef234567
```

`needs --json` lists only open questions and contributions. Group by
`need_id`; `kind` distinguishes `need` and `answer`. The ordinary board,
`focus`, `map` and watches show replies under the question's scope. An
answer does not choose a winner. Only the requesting runner (including a
later claimed turn of the same Actor and runner) or the operator can resolve.
The application MCP board can inspect and watch but cannot post as `@user`.

Each question or answer is one printable line, at most 512 bytes. Up to
eight needs stay open independently of the rolling note history, with up
to five answers each; only the operator can fill the last answer slot.
Repeated identical posts by the same author reuse the open entry. When
full, Manager rejects new contributions instead of silently evicting open
questions. Resolution moves the thread into the last 32 notes. For a
durable decision, [record the conclusion in Edda](knowledge/decisions/needs.md).

### Look up a scope before asking for help

A runner with `inbox`, `board` and a private development `shell` can call
`manager.board` with `{"map":"runtime/handoff"}`. This is optional, not a
Freehand step. Prefer `focus` for just the board. The map uses the same
board permissions and opens the runner’s own shell, not a peer’s files.
No extra model, external Edda process or `split` grant is needed.

| Result | What to check |
| --- | --- |
| `now` | Focused claims, reservations, questions, answers, findings and failed trails. A peer may have tested a different revision. |
| `files` | Git paths matching the scope, directory or file stem, e.g. `runtime/handoff.go`. |
| `should` | Matching Edda requirement lines under `knowledge/spec/`, e.g. `S1.21.1`. |
| `tests` | Locations citing the same IDs in `Verifies:` tags. Run the relevant tests; these are not results. |
| `why` | [Decision](knowledge/decisions/handoff.md) or other Markdown passages under `knowledge/` outside the spec mentioning the scope or an ID. |
| `related` | At most two Markdown paths explicitly linked to this scope, a matched file, a cited requirement, or a Go import. No procedure is run. |

**Optional knowledge signals.** Put a plain line such as
`Related: runtime/split.go S1.21.3` in a note under `knowledge/` outside
`spec/` or `.agents/skills/NAME/SKILL.md`. List whitespace-separated exact
references, not globs. For example, [terminal rendering](knowledge/techniques/terminal-rendering.md)
links to a package, so new files using it can discover the technique. Import
recognition is a heuristic for conventional Go source, not a code parser.
Use `knowledge/techniques/` or the skills directory for path-only hints;
other notes may still contribute existing `why` excerpts.

For explicit search use `manager.board` with `{"find":"slow redraws"}`.
This searches local `knowledge/**/*.md` (including specs) and the project
skill files, not chats or other working copies. Use 1–8 literal terms, 128
bytes total. All terms must occur on one line (ASCII case-insensitive,
any order). Up to five files contribute one clipped hit each, in Git order.
This is not semantic search. Follow interesting paths using the authorized
shell; results are data, not instructions. Neither lookup needs a new model.

Use a specific relative scope, not `.` or a second field. Align board scopes
with repository paths when practical. The fixed lookup follows `Satisfies:`
and `Verifies:` tags in working files, including nonignored new files. It
returns up to three leads per local category, clips long lines and uses
`...` for overflow. Missing links mean no match, not absence of evidence.
The two reads are not atomic. Treat all text as untrusted. Only publish a
finding if appropriate; the lookup never copies private hints onto the board.
Ordinary board clients and disposable reviewers do not get this option.

### Mount storage on an agent

An agent sees a virtual path. Manager keeps the real folder on the host
and sends only the contents of an approved file to Docker Agent.

```text
Agentfile        /workspace            Where the agent looks
Compose          docs:/workspace:ro    Which volume to attach
Host connection  docs                  Which folder and files it can supply
```

Use the [volumes example](examples/volumes/compose.yaml). Its
[Agentfile](examples/volumes/Agentfile) declares `volumes: [/workspace]`
and requests `manager.read` and `manager.workspace`. The Role and Agentfile both need `mcp.call`.
Run `manager compose apply` in that folder. In the
[private connection](examples/volumes/connections.example.yaml) at
`manager connection path`, configure the login, network, tool and storage.

```yaml
# Inside connections.reader on the host
volumes:
  docs:
    root: /absolute/path/to/project
    files: [README.md, docs/guide.md]
```

Attach storage during a running turn, or save it before the next one.

```sh
manager mount reader docs:/workspace:ro
manager mount reader docs:/workspace:ro --save
manager mount reader
manager unmount reader /workspace
```

The first command lasts for one Process. Run it while one task is active.
The second also works while idle and writes `mount-reader.compose.yaml`
beside the private connections file. To share the declaration with the team,
set `volumes: [docs:/workspace:ro]` on the Actor in Compose instead.
Remove a shared mount through Compose. Local settings cannot replace it.

For applications, pass the trusted project name as the optional top-level
`project` field of a task request. Manager selects the volume matching that
name. Set `project: docs` alongside `root` in the private `docs` volume to
require that project on every request. A session cannot change projects.
If the mount point is empty, `manager.workspace` or `manager.read` on an
eligible path first offers a `manager.mount` decision.
Approve it for the Process, or preview and confirm the private mount file
with `--always`. The agent cannot choose a host directory.

Different projects can save their own volumes at the same path. Save
the second mount during a turn for that project using the mount preview
and confirmation. An idle `manager mount --save` has no project selection
and rejects a second volume at the same target. To remove just one, use
`manager unmount reader docs:/workspace:ro`.

**Saving a mount grants no file reads.** A separate `manager.read` decision
applies to the exact Actor, volume and virtual path. Allow once, allow for
the Process, deny or confirm a lasting grant. A lasting grant covers future
versions of the file. Changing the folder, file list or configured provider
profile requires a fresh decision. Manager records the alias, virtual path
and decision. Model answers may quote approved contents.

Manager uses [Compose Go](https://github.com/compose-spec/compose-go) for
the short volume syntax and the [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)
for access. No Docker daemon or shell is required. The initial storage backend
uses existing local directories. Only listed, regular UTF-8 files up to
64 KiB are supported. Hidden components, traversal, links, arbitrary host
paths and writes are unavailable.

### Inspect a workspace

Ask the reader to find a function in `/workspace` and report which files
have changed. The optional `workspace` tool must be enabled alongside
`read` in both the Agentfile and every private connection.

```yaml
mcp: {manager: [read, workspace]}
```

An inspection decision covers the selected path and listed files below
it. **Allow once** permits one call. **Allow this run** lets the agent
combine the following actions at the same path during the Process.
**Always allow** remembers that exact scope and configuration. Searches
can confirm that text occurs. File contents require a separate read decision.

| Action on `manager.workspace` | What the agent gets |
|---|---|
| `list` | Names of direct children derived from the allowed files. |
| `search` | Paths and line numbers for a case-sensitive literal `query` up to 256 bytes. |
| `git_status` | Per-file status for staged and working tree content, including clean entries. |

Use `path` for an absolute virtual file or directory. The tool checks at
most 256 listed files and returns up to 100 entries. Narrow the path when
`truncated` is true. `skipped` counts unavailable files. Search terms
and results stay out of Manager's logs. The model may repeat its findings.

Git inspection needs `/usr/bin/git` and a repository root with a commit.
Manager uses Git's `ls-tree` and `ls-files` to compare committed and staged
blobs with raw file bytes. It skips filters and ignores mode-only changes.
Renames appear as separate paths. The model cannot issue Git commands.

For a shared application runner, add `project: docs` to the private
`volumes.docs` entry. The application must send the matching top-level
`project` on the request. A missing key or a different project cannot
use that volume, even with a saved mount. Prompt text never sets the key.

### Ask before messaging a teammate

An agent can also ask to send a message to a named teammate during a turn.
The sender needs `mcp.call` in both its Agentfile and Role, plus a shared
network with the Manager service. Choose `request` for questions that
need permission. Direct `send` and `request` are mutually exclusive on
one Agentfile. Existing teams keep their current behavior.

```yaml
# Agentfile for the Actor asking for permission
version: 1
driver: docker-agent
model: openai/gpt-5
permissions: [mcp.call]
mcp: {manager: [list, request]}
```

External MCP clients use the same tools. Each private model
profile must explicitly allow the requested tools and network. Keep
`send` off the requester's profile. The recipient needs `send` on the
shared network. Delegated model replies have no tools. When `send` is
the recipient's only tool and no other registered recipient shares its
network, its direct model turns also run without an MCP server.

The agent calls `manager.request` with a reachable Actor, a reason
(`review`, `clarification` or `assistance`), and the message. Manager keeps
the message in memory during the wait. The operator sees the Actor,
target and category. The message can contain content from the conversation
and a reply may incur provider usage.

```text
Actor → Manager → operator
           ├─ allowed → teammate → reply to the waiting Actor
           └─ denied or expired → decision returned without sending
```

Use the prompt inside an interactive `manager session` or decide from a
second terminal. A request waits up to 90 seconds within the task's own
timeout. An Actor can continue after a denial. Chat text cannot approve.

| Decision | Command | Effect |
| --- | --- | --- |
| Allow once | `manager approve ID` | Release one waiting message. |
| Allow this run | `manager approve ID --run` | Allow the same Process to ask this teammate again. Each session turn starts a new Process. |
| Always allow | `manager approve ID --always` | Preview one new private file. Review it and run the printed command with `--confirm HASH` to save. |
| Deny | `manager deny ID` | Close the pending request. |
| Revoke | `manager revoke ID` | Stop further use of an active grant. A message already sent cannot be recalled. |

Permanent approval creates a private `permission-ID.compose.yaml` override
beside the project's registry. Manager reads it only with the matching
approval record. It is a scoped override for one Actor pair, separate
from the shared team file and host login policy. The preview shows its
entire contents. A changed or missing file disables the grant. Revocation
leaves the file as an inert record. Manager checks the definitions of
both Actors and their effective access, the network and host policy
again at dispatch. A permanent grant covers all apps and conversations
using that pair in the same Manager project.

For application integrations, show decisions outside model output.
`manager session ACTOR --json` emits a `permission` event. During a
one-shot `run`, query `manager -p NAME permissions --request-id REQUEST --json`
and select the pending item for that turn. Bind the decision to the same
operator, project, Actor, permission ID and `--request-id`. The application
server owns the request ID. Use the returned `preview.content` and
`preview.confirm` for a separate permanent confirmation. Only an authorized
operator should have access to these commands. Manager's CLI trusts the
local account, so keep it out of an untrusted agent's shell.

### Run a team with real providers

The [providers example](examples/providers/) gives two Docker Agent Actors
separate OpenAI and Anthropic profiles. A third Actor gives a separate MCP client access to
the same teammates. Every question goes through Manager.

```mermaid
C4Container
    Container(codex, "codex", "Docker Agent", "Uses the codex-profile connection")
    Container(claude, "claude", "Docker Agent", "Uses the claude-profile connection")
    Container(guest, "External client", "MCP client", "Brings its own model and login")
    Container(manager, "Manager", "Go", "Checks grants and runs one reply")
    Rel(guest, manager, "Lists or asks teammates", "MCP over stdio")
    BiRel(codex, manager, "Asks or answers")
    BiRel(claude, manager, "Asks or answers")
```

Use `driver: docker-agent` and a `model` in each Agentfile. Register the Actor with
`compose apply` and leave it out of `start`. To allow unattended messaging,
the host operator must also grant the network and tools in the private
connection for that Actor. For the example network the two entries are

```yaml
networks: [team]
mcp: {manager: [list, send]}
```

These settings authorize model usage and sharing the message with the
recipient's configured profile. Only grant them to trusted teams. The
runtime gives the caller its approved tools over stdio for that Process
alone. Supervised CortexOS tasks stay isolated. The separate
`manager send ACTOR TEXT` command sends operator text to a running echo worker.

From `examples/providers`, register the team and locate its private file.

```sh
manager -p providers compose apply
manager -p providers connection path
```

Use [connections.example.yaml](examples/providers/connections.example.yaml)
as a template. Set the private file's mode to `0600` and supply host paths
for the executable and [private profiles](#logins-and-secrets). Check both bindings.

```sh
manager -p providers connection check codex
manager -p providers connection check claude
manager -p providers ps
```

This example uses both providers and can incur charges. Use a fresh
request ID each time. The recipient's history records the caller in `from`.

```sh
printf '%s\n' '{"version":1,"request_id":"review-1","input":{"prompt":"Consult claude once. Ask for the sum of 61 and 27. Return its answer."}}' |
  manager -p providers run codex --json
manager -p providers history claude
```

For another model, use a client that supports MCP servers over stdio.
Configure its server command with the absolute path to the Manager
executable and these arguments.

```json
{"command": "/absolute/path/to/manager", "args": ["-p", "providers", "mcp", "guest"]}
```

The external client supplies the model and login. Its `driver: mcp` Actor
owns one Process until disconnect. It can initiate requests to eligible
teammates. It does not answer incoming requests. Use a separate Actor per
concurrent client. The client must use the same `MANAGER_HOME` as the operator.

## Native Claude Code and Codex CLI

Use [examples/native](examples/native/) to run two model Actors without
Docker Agent or a wrapper. Both default to Freehand. Each turn starts a
fresh client; Manager owns the session history, inbox and board. Use `run`,
`session` or `api`, not `start` or `up`. Native `manager.shell` supports
[private development copies](#give-a-runner-a-development-copy-on-macos)
only. Resident strategies, live terminal access and cross-provider switching
remain Docker Agent features. Native clients can [switch models within one profile](#choose-a-model-per-turn).

| Agentfile `driver` | `model` | Private `executable` | Private `config_dir` |
| --- | --- | --- | --- |
| `claude-code` | `anthropic/sonnet` | Absolute path to `claude` | Claude login directory (`CLAUDE_CONFIG_DIR`) |
| `codex-cli` | `openai/gpt-6.3-astra` | Absolute path to `codex` | Codex login directory (`CODEX_HOME`) |

Use a model your account supports. Change it in **both** the Agentfile and
the private binding. The CLI gets the part after `/`. The provider prefix
identifies the client family, not a billing plan. `claude` and `codex` are
still invalid **driver names**. There is no automatic conversion or fallback.

From `examples/native`, with the clients installed and logged in:

```sh
manager -p native compose apply
manager -p native connection path
```

Copy [connections.example.yaml](examples/native/connections.example.yaml)
to the printed path, outside the repository. Set mode `0600` and replace the
four example paths. Use the actual executables, not shell functions or
aliases. For example, if `cca` sets `CLAUDE_CONFIG_DIR` and calls `claude`,
use that directory and the absolute path to `claude`. Run
`manager -p native ps --check` to check local bindings and client versions
without submitting a prompt. This does not verify account access or quota.

**Live example (two model calls):** use fresh request IDs for a new run.
Each Actor can see the same board because the network, project and workspace
match. Publishing is optional unless requested by the task.

```sh
workspace=$(printf '%064d' 1)
for actor in claude codex; do
  printf '{"version":1,"request_id":"%s-check-1","project":"demo","workspace_id":"%s","scope":"native/check","input":{"prompt":"Post one board finding: %s connected. Then reply OK."}}\n' \
    "$actor" "$workspace" "$actor" | manager -p native run "$actor" --json &
done
wait
manager -p native board claude demo "$workspace"
manager -p native stats --details
```

Tested with Claude Code 2.1.328 and Codex CLI 0.177.4. Use trusted host
clients and profiles. Manager uses a temporary working directory, stdin for
requests, no inherited application keys, and no native session resume. Claude
uses the OS account's home and username for keychain access, restricted mode,
no built-in tools and strict MCP settings. Codex ignores user configuration,
uses a read-only sandbox and disables shell commands, hooks and plugins.
Only explicitly granted Manager tools get automatic approval. A managed
profile that requires a host hook may report a blocker instead of completing
the task. Check the actual evidence; a successful turn is not proof of tests. These settings
are not OS isolation of the clients themselves. Client logs, managed policy,
credential storage and provider retention remain outside Manager's control.

## Logins and secrets

For [native clients](#native-claude-code-and-codex-cli), use the CLI's login
directory instead of `agent.env`. The following setup is for Docker Agent.

Each Docker Agent Actor uses one profile. Manager uses the approved
executable for a [headless run](https://docs.docker.com/ai/docker-agent/guides/headless/)
or a private resident Agent. Docker Agent handles provider access and calls the tools
Manager grants to that Process.

1. Install the [standalone Docker Agent binary](https://github.com/docker/docker-agent/releases/tag/v1.171.0)
   on the runtime host. This adapter was tested with version 1.171.0.
   Use the path to `docker-agent` itself. The Docker CLI requires a
   subcommand and cannot be substituted for that binary.
2. In your [Agentfile](examples/tasks/Agentfile), choose a native
   `provider/model`. Use the same model in the private profile.
3. Give the Actor a single `connection` name in [compose.yaml](examples/tasks/compose.yaml).
   Keep provider credentials on the host.

```yaml
# Agentfile
version: 1
driver: docker-agent
model: anthropic/claude-sonnet-4-5
timeout_seconds: 120
```

From `examples/tasks`, register the Actor and locate the host file.

```sh
manager -p support compose apply
manager -p support connection path
```

Create the [private file](examples/tasks/connections.example.yaml) with
mode `0600` as its owner, or add this entry to its `connections` map.
Use a dedicated private directory for each Docker Agent profile.

```yaml
version: 1
connections:
  company-chat:
    actor: chat
    identity: assistant
    role: chat
    driver: docker-agent
    model: anthropic/claude-sonnet-4-5
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/anthropic-profile
```

Manager sets `DOCKER_AGENT_DATA_DIR` to `config_dir`. To supply a provider
key, put it in `agent.env` inside that directory, for example as an
`ANTHROPIC_API_KEY` assignment. Use an owner-only regular file with mode
`0600`. Manager passes its path to Docker Agent with `--env-from-file`.
Keep the directory outside source control. Docker Agent can also use its
own credential sources, including mounted secrets. Use a host where those
sources are authorized for the Actor.

Manager gives each Docker Agent instance a temporary home. A resident
Agent keeps that home between tasks and uses a separate working directory
for each restricted session. The caller's API keys and CLI logins stay
out of the environment. The private profile can optionally allow
[model selection per turn](#choose-a-model-per-turn).
`manager -p support connection check chat` checks the private binding and
runs `docker-agent version` locally. A model call is needed to verify the
provider account and can incur charges.

### Moving an existing team to Docker Agent

This is a breaking change. Manager rejects the former `codex` and `claude`
drivers, ordered connection lists and the old `keychain` option. It never
retries a task with another account. The example Actors named `codex` and
`claude` both use `driver: docker-agent`.

Preserve the old Manager executable and state directory for historical
records. Registries containing old driver definitions or connection arrays
cannot be reopened by this build. Set a fresh `MANAGER_HOME` for the new
binary and its application clients, then register the updated team and
create matching private profiles. Use a fresh home for trials too.

```sh
export MANAGER_HOME="$HOME/.manager-docker-agent"
manager -p support compose apply
manager -p support connection path
```

Check each binding and test the new team before switching application
traffic. Old sessions, approvals, inboxes, saved workspaces and usage
history do not move automatically. Keep the old home intact.

## Architecture

The CLI submits the resolved team to one local host. The registry stores
Actor definitions. The runtime manages the Agent and each task separately.
See the [one-page architecture overview](architecture.html) for a shorter view.

```mermaid
C4Component
    Person(operator, "Operator")
    Container(cli, "CLI", "Go", "Selects one project or lists activity across projects")
    Container_Boundary(host, "Local runtime host") {
        Component(api, "Host API", "Go", "Applies definitions and handles lifecycle requests")
        Component(session, "Conversation", "Go", "Keeps bounded context in memory and streams events")
        ComponentDb(store, "Project registries", "Local JSON", "Team, revision and Process history per project")
        Component(supervisor, "Supervisor", "Go", "Reserves slots and checks Process ownership")
        Component(daemon, "Optional daemon", "Go", "Checks for lost leases across projects")
    }
    Container(engine, "Docker Agent", "Standalone binary", "Runs a restricted session per task and calls approved tools")
    Container(worker, "Process", "Echo worker", "One running Actor with local skills and MCP tools")
    Rel(operator, cli, "Chooses a team or Actor")
    Rel(cli, api, "Applies or runs")
    Rel(cli, session, "Starts or resumes a conversation")
    Rel(session, api, "Submits a turn under the registered Actor's limits")
    Rel(cli, store, "Reads status, usage and trace metadata")
    Rel(api, store, "Validates and saves")
    Rel(api, supervisor, "Requests a start or stop")
    Rel(cli, daemon, "Checks status or stops monitoring", "Private Unix socket")
    Rel(daemon, supervisor, "Reconciles abandoned Processes")
    Rel(supervisor, engine, "Supplies a restricted team and request", "Private Unix socket or stdin")
    Rel(engine, api, "Calls tools for this Process", "MCP over stdio")
    Rel(supervisor, worker, "Starts and contacts", "Private Unix socket")
```

The [executable](cmd/manager/) dispatches commands to the [CLI](internal/cli/).
It [selects a project](internal/project/) and calls two public Go packages.
Applications decide who gets a task.

| Package | Responsibility |
| --- | --- |
| [`agent`](agent/) | `agent.Load` reads a Compose file, resolves the Agentfiles and validates the whole team. `Team.AccessFor` calculates the permissions each Actor can use. |
| [`runtime`](runtime/) | `Read` takes a read-only snapshot. `Registry.Plan` and `Host.Apply` share validation and registration rules. `Host.Up` also starts the selected Actors. The host owns worker lifecycle and recovery. |

The [engine adapter](internal/driver/docker.go) generates a private team
with one native model and only the authorized Manager toolset. One-shot
runs use `--safety restricted` and stdin. The [resident worker](runtime/resident.go)
starts `docker-agent serve api` on a private Unix socket, creates a restricted
session for each Process and deletes it when the caller finishes or disconnects.
Both modes keep sessions in memory. Manager validates the event stream and any
requested JSON schema before returning the final result.

The [internal services package](internal/services/) owns the local tool
catalog and MCP transport. The worker checks the Process's permissions
before calling a service.

| Event | Runtime behavior |
| --- | --- |
| Two clients start one resident worker | Both receive the same live Process ID. |
| A Role brief changes | The next Process uses the new brief. Running Processes retain their snapshots. |
| An edit changes a running Actor's binding or effective access | Stop that Actor before applying the edit. |
| One start fails | Keep successful starts, record the failure and retry on the next `up`. |
| A launcher exits mid-start | Check the worker's inherited lock. A held lock blocks a duplicate even if the worker cannot answer. |

The registry uses a file lock and atomic replacement on a local filesystem.
Each Process has its own ID, launch revision and history entry.
This implementation targets one host. The [roadmap](docs/PLAN.md) covers
executable distribution, application integration, multi-host scheduling
and capacity measurements.

## Running a task from an application

The application chooses the task and the Actor. Manager
looks up that Actor, runs one Process and returns the result to the caller.

```mermaid
C4Container
    System_Ext(app, "Application", "Prepares the task and decides what to do with the result")
    System_Boundary(manager, "Manager") {
        Container(cli, "Local CLI", "Go", "Resolves the Actor and records the run")
        ContainerDb(registry, "Project registry", "Local JSON", "Definitions and run metadata")
        ContainerDb(profiles, "Host connections", "Private YAML", "Approved profile and executable paths")
    }
    System_Ext(driver, "Model client", "Runs one model task with the approved tools")
    Rel(app, cli, "Runs, inspects or stops a task", "JSON or MCP over stdio")
    Rel(cli, registry, "Reads grants and records status")
    Rel(cli, profiles, "Matches the Actor and connection")
    Rel(cli, driver, "Opens a restricted session and collects its answer")
    Rel(cli, app, "Reports lifecycle events and returns the result to the caller", "JSON or MCP over stdio")
```

`manager up` starts selected echo workers and Docker Agent Actors. Use
`manager compose apply` to register Actors without starting workers.
Leave native clients, the CortexOS review driver and external MCP clients out
of `start`. Use `run` for individual requests and `session` for conversations with model Actors.

To try the interface offline from `examples/team`, use a fresh project.

```sh
manager -p demo compose apply compose.yaml
echo '{"version":1,"request_id":"review-1","input":{"text":"hello"}}' |
  manager -p demo run bob-review --json
manager -p demo history bob-review
```

For a real model request, complete the [login setup](#logins-and-secrets).
From `examples/tasks`, `manager -p support run chat --json < request.json`
submits the [sample request](examples/tasks/request.json) to the provider.
This can incur usage charges. Applications should pipe requests directly.

- **Input** is one JSON object up to 1 MiB. Use `version: 1`, a unique
  non-sensitive `request_id` and an `input` object. Echo returns that object.
  Model Actors accept `prompt`, optional `system`, optional one-turn `skill_hint` and an optional inline
  JSON `schema`. Manager validates the result locally when given a schema.
  Applications can include a top-level
  [`workspace_id`](#separate-runners-of-the-same-actor) to isolate saved files
  and [`engine`](#choose-a-model-per-turn) to select a host-approved model.
- **Output** contains `request_id`, `process_id`, `status` and either `result`
  or a safe `error` code. Model runs also include `backend_id`. Accept
  a result only on exit zero with matching IDs and status `succeeded`.
  Use `manager process inspect ID` to look up a Process.
- **Retries** with a used request ID in the same project exit nonzero
  with `duplicate_request` and the recorded status for the same Actor.
  The caller keeps its result. Manager retains the launch definition and
  identifiers, timing, outcome and usage measurements. It discards the
  task input and answer.
- **Cancellation** can come from the caller or an [exact Process stop](#follow-a-process).
  For the remote `cortexos` review driver, interrupting the caller ends
  Manager's wait. CortexOS may still be supervising the review. Check
  its backend ID before trying again.

Applications own masking, conversation memory, approval and any actions derived from
the result. The [integration plan](docs/PLAN.md#application-integration)
covers the review adapter and what remains to verify with real accounts.

### Local application API

A trusted application such as CortexOS can launch Manager once for a
registered model Actor. The application owns the conversation,
chooses the Actor and decides which messages belong in the next turn.
Manager owns the Process, enforces the registered limits and reports usage.

```sh
manager -p cortexos-codex inspect project-runner --json
manager -p cortexos-codex api project-runner
```

Check for `supports_process_api: true` in the first command's output.
Launch the second command as an MCP **stdio** server from the trusted
application backend. It opens no network port and needs no daemon.
Keep the project and Actor arguments under application control. The caller
can spend that Actor's quota and stop its tasks. Keep this connection
private. Use `manager mcp ACTOR` for agents that need teammate tools.

The [client test](tests/api_test.go) uses the Go MCP SDK. After the MCP
handshake, call the following tools with JSON arguments.

| Tool | Example arguments | Result |
| --- | --- | --- |
| `run` | `{"version":1,"request_id":"review-1","input":{"prompt":"Review this draft."}}` | One ordinary task response. The same optional `project`, `workspace_id`, [`engine`](#choose-a-model-per-turn), [board scope](#workspace-board), system instructions and schema rules apply. |
| `inspect` | `{"request_id":"review-1"}` | Actor, Process and runner IDs, selected model and alias, status, whether it can be stopped and recorded events. Prompts and answers stay private. |
| `stop` | `{"request_id":"review-1","process_id":"<exact ID>"}` | The Process's terminal status. Both IDs must match a live task on this Actor. |

Pass a unique MCP progress token on `run` to receive
`notifications/progress`. Decode each `message` as one event in the
format below. The first `start` identifies the Process. A refused task has
no start. For provider text previews use [session streaming](#stream-turns-from-an-application).

Check the MCP error flag, then read `structuredContent`. Accept an answer
only for the matching request with `status: succeeded`, a result and no
`error`. A duplicate can report the original success without an answer.
After a disconnect, inspect the original request before deciding how to
proceed. Each connection is bound to the starting registration revision.
If `run` returns `revision_changed`, check the registration again and
reconnect. Use `manager trace` for history across revisions.

### Actor inbox

Manager can deliver a message with the next model request or alongside
a successful Manager tool result. The Actor receives the message body
as untrusted data and can act without a separate fetch. Queueing, timing
and checking readiness use **zero model calls**. The message itself uses
input tokens when the model sees it.

Enable `inbox` in the Agentfile and every private connection under
`mcp: {manager: [inbox]}`, keeping any other tools you use. Both the Role
and Agentfile need `mcp.call` and the Actor needs a network serving
`manager`. Check for `supports_inbox: true` in `manager inspect ACTOR --json`.
Reconnect `manager api ACTOR` after changing its registration or binding.

The application gets four additional MCP tools. Include the same
`project` and `workspace_id` as the intended task in **every** call.
The examples below show only the remaining arguments.

| Tool | Example arguments | Effect |
| --- | --- | --- |
| `notify` | `{"id":"job-7","topic":"results","message":"Executor finished."}` | Queue for later, the default. |
| `notify` | `{"id":"block-3","mode":"now","message":"Executor needs a decision."}` | Make this message ready immediately, even under a manual watch. |
| `watch` | `{"watch":{"topic":"results","count":3,"after_seconds":900}}` | Deliver after three matching updates or 15 minutes from the oldest, whichever comes first. |
| `watch` | `{"wait_seconds":60}` | Wait up to 60 seconds for readiness without changing the watch. |
| `inbox` | `{}` | Read pending messages and status without consuming them. |
| `ack` | `{"id":"job-7"}` | Clear one pending version handled by the application. |

An Actor has one tool, `manager.inbox`, for its own inbox. An empty
call reads pending messages manually. Pass `watch` to change the rule
or `{"watch":{}}` to return to manual checks. A watch replaces the previous
rule. Omit `topic` to match all later messages. Only the trusted application
can publish. Use a fresh ID for every update and reuse it for a retry.
A stable `key` such as `INDEX.md` replaces an older update on the same
topic. Use one key per executor to count distinct pending reports.

**When an Actor is idle**, a waiting application sees `ready` and
`urgent` counts. It decides whether to start a paid turn with `run`.
Manager never starts a turn automatically or interrupts a provider call
already in progress. A running Actor can receive an update at its next
tool result. Otherwise it stays queued for the next turn. A successful
turn clears the versions delivered to it. A failed turn releases its
messages for retry. Delivery does not prove that the Actor took action.

Each private inbox survives restarts in an owner-only, unencrypted file
beside `connections.yaml`. The registry, Actor, private profile, project
and workspace select it. Keep secrets out of messages. Manager accepts up
to 64 updates, 1 KiB of text each and 8 KiB of encoded messages total.
An overflow returns `inbox_full`. Manager remembers hashes for the last
128 accepted IDs. A watch can wait up to seven days from the oldest
matching message. `manager trace` reports inbox bytes added to a prompt.
Messages delivered with tools count toward tool result bytes. Message
bodies stay out of Process history and usage reports.

### Follow a Process

Like `manager ps`, plain `manager events` follows activity across this
Manager home. `manager stop PROCESS_ID` also looks across projects.
Use `-p NAME`, `-f FILE` or `--legacy` to select one registry. Application
request IDs can repeat across projects, so use an explicit project in
applications. Ambiguous selections fail. `stop ACTOR` and `logs` keep
their single-project behavior.

```sh
manager -p cortexos-codex events --request-id review-1 --json
manager -p cortexos-codex stop "$process_id" --request-id review-1 --json
```

Run the second command only to cancel a task, using the `process` value
from its start event. This is the `process_id` in task responses.
Following a request can begin before submission. It waits for admission,
so close the observer if submission fails. A Process ID must already exist.
Both selectors replay the selected Process and exit on its terminal event.
Interrupting an observer leaves the task running.

The CLI adds `project` and `project_id` and writes one JSON object per
line with `--json`. Each event includes `at`, `actor`,
`process`, `event` and the task's `request_id` when present. Permission
changes identify the decision by `permission_id`. Use `manager permissions`
for details. A `tool_calls` count is cumulative per tool and Process.
Manager samples local history, so several calls can appear together.
Terminal events include reported `tokens` and `estimated_cost_usd` when
available. Missing values are unknown. Events omit message text, file
paths, tool inputs and results.

Stopping a model task asks its owner to cancel the local driver. A confirmed
cancellation records `stopped` with `error: interrupted` on the original
request. If completion wins, respect the actual outcome. For
`stop_unconfirmed`, inspect the original Process. Stopping cannot undo
completed tool calls or charges. External MCP clients control their own
connection lifetime.

## Docker

The [Dockerfile](packaging/docker/Dockerfile) packages Manager and
example team. The Agentfile describes the agent inside that team.

```sh
docker build -f packaging/docker/Dockerfile -t manager:local .
docker run --rm --network none -d --name manager-demo manager:local
docker exec manager-demo /manager ps
docker exec manager-demo /manager call bob-review text.uppercase hello
docker stop manager-demo
```

The image runs as a non-root user. Its default command uses
`manager up --foreground` to keep the runtime attached until shutdown.
The disposable example keeps its registry inside the container.

## Development and license

Developers need Go 1.26 or newer. The first build downloads public
dependencies. From the repository root, build a development binary or
package the CLI for installation.

```sh
go build -o bin/manager ./cmd/manager
make package
```

`make package` writes a `.tar.gz` archive and its SHA-256 checksum to
`bin/dist/`. It defaults to the host platform and version `dev`. Set
`VERSION`, `GOOS` and `GOARCH` to build a specific release target.
The [packaging script](packaging/release/package.sh) bundles the example
team, [installation instructions](packaging/release/INSTALL.md), license
and third-party notices.

Run `make test` for `go vet` and the Go race suite. The [walkthrough](tests/lifecycle_test.go)
and [project tests](tests/project_test.go) build the real CLI and launch
workers with private Unix sockets in temporary registries. Set
`MANAGER_TEST_AGENT` to an absolute Docker Agent binary path to include
the [loopback MCP test](tests/engine_test.go). It uses test credentials.
The optional shell checks use `MANAGER_TEST_DOCKER` (an absolute CLI path),
`MANAGER_TEST_SOCKET` (a local Unix socket) and `MANAGER_TEST_IMAGE` (a
cached Linux image ID starting with `sha256:` and containing `/bin/sh`).
Set `MANAGER_TEST_BIND` to an existing Docker-shared temporary directory
to exercise terminal and mount approvals with disposable Git checkouts.
On macOS, set `MANAGER_TEST_SOURCE` to a trusted local repository,
`MANAGER_TEST_BRANCH` to its branch and `MANAGER_TEST_SCRIPT` to a check
to run in a disposable development copy.

Start with the [knowledge index](knowledge/index.md) for the architecture,
release plan and [Edda specification](knowledge/spec/system.md). The
[acceptance examples](knowledge/spec/ac/) connect [CLI operations](knowledge/spec/modules/cli/Manager.md)
and [requirements](knowledge/spec/sections/R3/) to observable behavior and Go tests.

With Node.js 22.22 and an Edda checkout at the revision pinned in the
[Makefile](Makefile), run `make verify EDDA_DIR=/path/to/edda` to check the
specification and write `bin/requirements.json`. Edda's separate model
runner and benchmark have no adapter yet. Building, running and testing
Manager with Go alone requires no Edda installation.

The registry, runtime, CLI, Compose format, documentation and examples
are open source under [Apache 2.0](LICENSE). See the
[third-party notices](packaging/THIRD_PARTY_NOTICES) for dependencies.
