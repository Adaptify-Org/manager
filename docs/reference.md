# Manager reference

Everything Manager does today, in detail. The [README](../README.md) is the
one-minute introduction.

## Contents

- [Manager and the application](#manager-and-the-application)
- [What Manager supports](#what-manager-supports)
- [Install](#install)
- [Try it](#try-it)
- [Commands](#commands)
- [Investigate agent usage](#investigate-agent-usage)
- [Keep an Actor online](#keep-an-actor-online)
- [Interactive sessions](#interactive-sessions)
- [Task limits](#task-limits)
- [Projects](#projects)
- [Compose a team](#compose-a-team)
- [Logins and secrets](#logins-and-secrets)
- [Architecture](#architecture)
- [Running a task from an application](#running-a-task-from-an-application)
- [Docker](#docker)
- [Development and license](#development-and-license)

## Manager and the application

Manager is the **registry and runtime for agents**. It registers Actors
from declarative files, keeps each Actor's environment, runs each admitted
task as its own Process on an approved engine, and returns a checked result
with a record of what the run did and spent. Between Actors it carries
messages, board notes and exact changes, and proves who wrote them.
Manager answers two questions about a run: may it, and what did it do?
The application chooses everything else: which task, Actor and instance,
when, in what order, what extra context the model sees, and what follows
from the result.

**Boundary test:**

1. Choosing among allowed options goes to the application. A model
   choosing within its grants counts as the application choosing.
2. Anything that needs a fact only the runtime can prove (a live Process,
   the real caller, sandbox contents, spend), or that must hold against
   the model, goes to Manager.
3. Anything that needs an application's vocabulary or repository layout
   goes to the application, whatever line 2 says.

There are two kinds of approval: Manager approves what a run may touch,
and the application approves what a result causes.

Describe an agent in an [Agentfile](../examples/tasks/Agentfile), assemble a
team in [compose.yaml](../examples/tasks/compose.yaml), and run `manager up`.
You can deploy a team without writing orchestration code.

- The **registry** pairs an Identity with a Role to create an **Actor**,
  such as Alice working as a reviewer. An Actor stays registered between tasks.
- The **runtime** starts the selected Actors and manages how long each
  model Actor [keeps its Agent online](#keep-an-actor-online). Each request
  gets a separate **Process** with its own tools, permissions and usage record.

Run `manager ps` from any directory to see which Actors are ready, online
or working. Use `manager down` to stop a team's idle workers and keep its history.

**Docker Agent runs each model task, or the [Claude CLI](#claude-subscription-through-the-claude-cli)
does for an account with `driver: claude`.** Manager supplies the Role and approved
[MCP tools](https://docs.docker.com/ai/docker-agent/tools/mcp/), checks the answer,
and records usage. Existing teams need the [migration steps](#moving-an-existing-team-to-docker-agent).

## What Manager supports

| Capability | Available today | Our vision |
| --- | --- | --- |
| Agent definitions | Set a default model in an Agentfile. Optionally [choose a model per turn](#choose-a-model-per-turn) on the same instance. | Share model policies across teams. |
| Deployment | Preview changes and [keep an Actor online](#keep-an-actor-online) until stopped, until its assignment ends or until an idle timeout. | Deploy teams across hosts and scale them independently. |
| Tools and access | Use permissions and logical networks to control access to built-in MCP tools. | Deploy MCP servers alongside agents and manage their secrets. |
| Agent shells | Start with an [offline sandbox](#give-an-agent-a-shell), [resume saved work](#resume-work-across-sessions) or grant one instance a [live terminal](#give-one-instance-a-live-terminal). | Manage saved workspaces across hosts. |
| Memory and storage | Start each run on the Actor's own notes in `$HOME/MEMORY.md` when persistence is enabled, in a container or a development copy. [Mount read-only volumes](#mount-storage-on-an-agent) to browse files, search for text and inspect Git changes with approval. | Connect to CortexOS memory and choose which Actors share it. |
| Communication | [Connect model Actors and external MCP clients](#run-a-team-with-real-providers) to discover teammates and exchange questions and replies. Model Actors can [see who is working on what](#workspace-board) and [receive updates](#actor-inbox) during a turn. | Respond to events and deliver messages across hosts. |
| Application control | [Run, inspect and stop a task](#local-application-api) from a trusted MCP client. [Follow Process events](#follow-a-process) without reading prompts. | Support remote application clients. |
| Operations | List every agent, monitor interrupted work with the [local daemon](#local-daemon), [trace usage](#investigate-agent-usage) across delegated tasks and [set task limits](#task-limits). | Coordinate budgets across hosts. |
| Sessions | [Talk to a model Actor](#interactive-sessions) and reconnect to a conversation held in memory. | Resume conversations after a host restart through application-owned memory. |

**The current prototype runs locally on macOS and Linux.** The bundled echo
worker repeats messages, returns skill instructions and calls a local MCP
tool. You can try it without a model key. Applications can also
[keep Docker Agent online](#keep-an-actor-online) across tasks. The CortexOS
driver delegates a supervised review to a separate CortexOS installation.

[Install](#install) · [Try it](#try-it) · [Commands](#commands) · [Projects](#projects) · [Compose a team](#compose-a-team) · [Logins](#logins-and-secrets) · [Architecture](#architecture) · [Applications](#running-a-task-from-an-application) · [Docker](#docker) · [Plan](PLAN.md)

## Install

Manager ships as **one executable**. The bundled demo needs no Go, Docker
or source checkout. Model tasks also require [Docker Agent](#logins-and-secrets).

**Preview status** — local packages are ready to try. Public downloads
are part of the [first release](PLAN.md#day-one-installation).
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

The [example team](../examples/team/) comes with the executable. Start in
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
| `manager candidate CANDIDATE FILE` | Write a [checked candidate](#take-a-checked-candidate)'s Git bundle to a new file outside the Manager home. Write one JSON object to stdout. |
| `manager shell ACTOR PROJECT` | Open the approved [Docker terminal](#give-one-instance-a-live-terminal) without calling a model. |
| `manager api ACTOR` | Serve the [local application API](#local-application-api) over MCP on stdin and stdout for one Docker Agent Actor. |
| `manager board ACTOR PROJECT WORKSPACE_ID [--json]` | See [who is working on what](#workspace-board) and what teammates have learned in a shared workspace. |
| `manager connection path` | Print the private path for this project's host configuration. |
| `manager connection check ACTOR` | Check the registered binding and local prerequisites without submitting a task. Model Actors ask each approved account's engine, without a model call, whether its login or key is there, and name the first account that fails. |
| `manager connection login ACCOUNT` | Sign a Docker Agent account of provider `chatgpt` in to ChatGPT on your terminal. See [ChatGPT sign-in for Docker Agent](#chatgpt-sign-in-for-docker-agent). |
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
| `manager session ACTOR` | Start an interactive conversation with a registered Docker Agent Actor. |
| `manager mcp ACTOR` | Attach an external MCP client to its own registered Actor over stdio, or use a running echo worker for testing. |
| `manager logs -f [ACTOR]` | Follow starts, delegations, tool counts and endings. Omit `-f` for a single listing. Entries exclude messages, tool arguments and skill contents. |
| `manager events [--json]` | Follow active and new Processes. Select one with `--process ID` or `--request-id ID` to exit when it finishes. |
| `manager events --request-id ID --ag-ui [--commands]` | [Follow one run as AG-UI events](#follow-a-run-as-ag-ui-events): its shell commands and sends as they start and end. |
| `manager stop PROCESS_ID [--request-id ID]` | Stop one resident worker or active Docker Agent task. Check the returned status for the actual outcome. |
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
| How much did each account and model use? | `manager stats --by account` |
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
`connection`, `account`, `model`, `session`, `workflow` or `request`. An
account row is one account with one model, shown as `account/model`; runs
recorded without an account show `(unknown)`. A workflow is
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

A running model task shows `pending` until its provider reports its first
model call. After that it shows `partial` tokens, estimated cost, model
calls, context size and limit, and the time left before its deadline.
Values the provider has not reported stay unknown. Totals, averages and
peaks count only finished runs. A task that ends without its final counts,
for example when its Manager process is killed, keeps only its partial
reading: stats show its tokens as `missing` and budgets treat them as
unmeasured.
An external MCP client owns its own model usage. Manager can observe
its calls without seeing its tokens. In one project, `manager logs -f`
shows the sender and parent when a delegated task starts. A `tool_calls`
entry gives the cumulative count per Process and tool at observation
or completion. It cannot reconstruct exact invocation times.

### The Actor's own meter

A model task sees its own live reading too. Every Manager tool result it
receives ends with one separate line built from its Process record:

```text
Manager meter: 3 model calls, context 18.2K of 200K, 41.5K tokens (36K cached), est $0.0412, 2m05s elapsed, 7m55s left
```

Values its provider has not reported are left out, so before the first
model call the line shows only the elapsed time and the time left. The
line is informational and only for the model. Manager never reads it back
and writes it to no event, log or history. External MCP clients and
`manager call` do not get it.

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
  Docker Agent `last_message` once and skips snapshot updates. A failed result can still consume tokens.
- **Visible context** in `trace` lists the largest components first.
  `prompt`, `system`, `role` and `schema` measure the request fields and
  Role brief. `history` measures serialized conversation replay, which
  is 0 for an Actor whose shell is a development copy. A repeated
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
  definitions as JSON and the combined text of observed successful results,
  including a model task's meter line.
  The client decides what to pass to the model. Manager records sizes and
  counts without saving task bodies, tool arguments or answers.
- **Tools** count observed Manager MCP calls by name in Docker Agent
  events or an attached MCP client. Discovery during startup is excluded.
  Tool counts do not measure tokens per tool.
- **Coverage** shows how many runs reported each measurement. In detailed
  JSON, `token_status` distinguishes `reported` (including zero), `partial`,
  `pending`, `no_record`, `missing`, `invalid` and `unavailable`. When cache reads are
  reported, `input_excluding_cache_reads` includes cache writes.
- **Estimated USD** uses the latest positive Docker Agent `usage.cost` per run.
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
[tasks example](../examples/tasks/compose.yaml), keep the Roles, Identities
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

`done` applies to the whole Actor, including all its instances.
Call it when all assignments sharing that Actor have finished. The next
request wakes an Agent released by `done` or idle expiry. An explicit
stop clears automatic wake. Registration alone (`manager compose apply`)
also leaves the Actor available for a one-shot `run` until you start it.

Each request gets a fresh restricted Docker Agent session with its own
Process ID, tool grants and usage. Keep conversation context with
`manager session` or in the application. Releasing an Agent preserves
registrations and [persistent workspaces](#resume-work-across-sessions).
Use `manager restart ACTOR` after changing the executable, private profile
or `agent.env`, or after an upgrade changes Manager's instruction to the
model. A changed binding blocks reuse. If Docker Agent cannot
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
provider invocation with the retained conversation in the prompt, apart
from a text session on a Claude CLI account (below).
This replay can consume input tokens. Failed turns stay out of context.
An Actor whose shell tool works on a
[development copy](#give-an-instance-a-development-copy-on-macos) gets no
replay: each turn is in its [run record](#read-the-record-of-earlier-runs),
which later turns read with the shell. An Actor whose role cannot call
the shell keeps the replay. If the copy comes or goes between turns, or
while Manager admits a turn, that turn fails with `session_connection_changed`.
After the first successful turn, Manager pins the selected profile.
If the registration revision or profile configuration changes, start a
new session. Turns within a session run one at a time. Independent
sessions can run in parallel when the Actor has enough slots.

In a foreground text session (`manager session ACTOR` without `--json`,
`--detach` or `--resume`) on a
[Claude CLI account](#claude-subscription-through-the-claude-cli), the CLI
keeps the conversation itself between turns. The first turn starts it
under an id Manager makes, with the Actor's notes and record line; each
later turn resumes it without them and without the replay, so it is one
model call with a warm cache. Each turn's Process holds only that turn's
spend: its cost is the CLI's reported total less the last one (a smaller
total counts whole), and its tokens are its own model calls' unless the
reported totals match them, so daily limits count every turn once. A
request with a `schema` and a turn that names another account run fresh,
as before, and leave the conversation alone. JSON and detached sessions,
and every other engine, keep the replay: the stored conversation and its
accounting are proven on the operator's own terminal first.

When the CLI cannot resume the conversation or reports another id in it,
the turn fails with `driver_failed`, cause `conversation_lost`; when the
conversation is too long for the model, cause `conversation_too_long`.
Any other failed turn ends the conversation too, while Ctrl-C or the
timeout keeps one a turn already stored. One line on standard error says
so, such as `conversation lost: the Claude CLI could not continue it; your
next turn starts a new conversation, so repeat what it needs to know`.
The next turn starts a new conversation, with the notes and record line
where the Actor has them, and the replay of earlier turns where it has no
run record. The CLI's automatic compaction stays on in a conversation;
the meter counts the calls the CLI reports, so after a compaction each
turn's tokens fall.

The CLI stores the conversation as `projects/FOLDER/ID.jsonl` in the
account's `config_dir`, where FOLDER is a SHA-256 of the Manager home and
the Actor, so two Actors never share one. While the session lives it holds
a lock on `conversations/ID.lock` beside `connections.yaml`. When the
session ends, Manager removes that one file, never through a link, then
the folder when empty and the lock file, and names on standard error
anything it could not remove. A session that is killed, or ended by a
second Ctrl-C, leaves them: the Actor's next text session on that account
removes each such file whose lock no live session holds, and every lock
file no session holds, so two sessions of one Actor can run side by side.

In text mode a conversation also shows, on standard error, what each turn
does; standard output holds the answers byte for byte as before. A turn
whose run keeps a [record](#read-the-record-of-earlier-runs) shows each
shell command as it starts, as `$` and its first line with a count of
any more lines, then its end: `exit` and the status, or `failed:` and
the error. Control characters in them, and in every field of a permission
prompt, show as escapes such as `\x1b`, and a backslash shows doubled,
so neither a command nor a path the model chose can erase or hide a
line. After every turn that ran, one line says what the turn used and
how long it took, in the form of the Actor's
[own meter](#the-actors-own-meter), such as
`Manager meter: 1 model call, 15 tokens, 3s elapsed`. A turn whose
messages teammates answered adds, after the lead's own numbers, what the
replies under it used, at any depth, such as `; teammates: 3 replies, at
least 46.2K tokens, est at least $0.1555 for 3 of 6`: `at least` where a
reply has no usage reading or one its sender's end cut short, and for
how many replies the cost is known when an account, such as a ChatGPT
one, reports none. The context and the cache share stay the lead's.
Ctrl-C ends the
running turn and keeps the conversation. A second Ctrl-C before that turn
has ended kills, with SIGKILL, the engine's process group, Manager's tool
server and the process group of each command still running, even one
that ignores SIGTERM, says what it killed and ends Manager at once with
status 130. A closed terminal's SIGHUP, or a SIGTERM, during a turn does
the same, teammates answering the turn's messages included, and ends
Manager with status 129 or 143. No signal reaches a command inside a container, which ends
when its tool server does, or a process that left its command's group,
and the message says so. Whenever a run ends, Manager also kills the
group of any command its tool server left running. One process escapes
that: after the tool server died, a process that outlives its command's
group leader is not killed, because once the leader has ended Manager
can no longer prove the group is still that command's. With `--resume` the
turn runs in the detached session's own process: Ctrl-C closes the
connection, the session ends the turn, and Manager says so and names
`manager stop` with the turn's Process ID; it kills nothing. A line
answers a permission prompt only if it arrives while the prompt is on
screen; a line typed before it stays the conversation's, and no prompt
starts once Ctrl-C has ended its turn. With no turn running Ctrl-C, SIGHUP
or SIGTERM ends the conversation at once, as the end of input (Ctrl-D)
does; with `--resume`, SIGHUP or SIGTERM ends the wait and the
conversation. `--model PROVIDER/MODEL` and `--account NAME` choose the model and
account of every turn, as a request's `model` and `account` do. When
standard output and standard error are both a terminal, `NO_COLOR` is
unset and `TERM` is not `dumb`, text mode draws a theme in the
terminal's own 16 colours: a `›` prompt, one status line redrawn in
place while a turn works, each tool call as one dim line with a green
check and its time or a red cross and why, a notice that the
conversation was lost or ended in amber, the answer after a bullet
with its Markdown rendered a line at a time, and a footer such as
`1 call · 3.7K tokens, 46% cached · est $0.0086 · 3s`, and below it a
dim line such as `teammates: 1 reply · 15 tokens · cost unknown` after a
turn with replies. The theme shows a
command and the answer as they were written, tabs and backslashes
kept, and any other control character in reverse video in caret
notation such as `^[` for the escape character, so it can neither reach
the terminal nor pass for the model's own text. `--plain` keeps
the output described above, byte for byte, as everywhere else. A
`--json` client gets only the events below.

### Stream turns from an application

Keep `manager session ACTOR --json` open or add `--resume ID`. Write one
[task request](#running-a-task-from-an-application) per line with a fresh
request ID. Read one JSON event per line. Wait for `result` before sending
the next turn. Ordinary `manager run ACTOR --json` stays single-response.
If you [select a workspace](#separate-instances-of-the-same-actor), send the
same `workspace_id` on every turn, including after reconnecting.
When the Actor reports `supports_session_capture`, a turn can send
`capture_changes: true` and `previous_change` to
[capture its changes](#review-an-instances-changes) like a one-shot task.
A turn that carries `review` is refused with `handoff_unavailable`. Send
the review as a one-shot `run`, and send no turn to the captured instance
until it returns.

| Event | Meaning |
| --- | --- |
| `session` | The stream is open. Only detached sessions support reconnecting. |
| `started` | Manager admitted a task and assigned `process_id`. |
| `tool` | The provider announced an approved Manager tool. |
| `delta` | Provisional answer fragment. Display only. Schema-constrained requests omit previews. |
| `result` | Final task status with a validated result or a safe error code and its [cause](#failure-causes). A refused request can go straight to this event. |

### Let an agent work in your own folder

The [terminal example](../examples/terminal/) gives one Actor a shell on your
own computer, so you can talk to it at your terminal while it works in
your folder.

**Read this first.** A host shell runs every command as you, through your
login shell, with your files, your environment and your network, and no
sandbox. Changes, deletions and network calls take effect at once. That
includes Manager's own files: the Actor can read and change its
connections file, the registry and the record of its own runs. Its record
is a log of what it ran, not evidence, and no limit Manager sets on a
command can be enforced. Give the grant only to an Actor you would let
use your account.

The example also has a coder, which the terminal Actor can send a whole
task with `manager.send`. The coder works on it as itself, sandboxed and
offline in its own development copy; see
[A teammate that works on a message](#a-teammate-that-works-on-a-message).
Its answer is text the terminal Actor reads with your rights.

1. From `examples/terminal`, run `manager -p terminal compose apply`.
2. Store the [private connection template](../examples/terminal/connections.example.yaml)
   at the path `manager -p terminal connection path` prints, with mode
   `0600`. Set the Claude CLI executable and its sign-in folder, as in
   [Claude subscription through the Claude CLI](#claude-subscription-through-the-claude-cli).
   `host_shell: true` is the grant.
3. Go to the folder the agent should work in and talk to it:

```sh
cd /path/to/your/folder
manager -p terminal session terminal
```

Each command starts in the folder where you ran `manager session`,
through your login shell (`$SHELL -l`, or `/bin/sh` without one) with
`HOME`, `SHELL`, `PATH`, `USER`, `LOGNAME`, `LANG` and `TMPDIR` from
that command; your profile sets the rest. The engine never gets your
environment. Each command has 90 seconds unless the model sets
`timeout_seconds` on that call, and long output goes to a file the answer
names, as on a development copy. The Actor's notes, output files and run
record stay under the Manager home, keyed by the Actor, whichever folder
you talk from. `$MANAGER_NOTES` names the notes file, which Manager shows
at the start of each run as untrusted notes, and `$MANAGER_RECORD` the
record. Everything such a run is sent, on either engine, names the notes
that way, never `$HOME/MEMORY.md`: there `HOME` is your own home. Capture, review, candidates, `$MANAGER_BASE` and moving a copy do
not apply.

Only a foreground `manager session` in text mode runs such an Actor, one
turn at a time. Manager refuses a host-shell Actor on every application
route (run, the API, the JSON stream, detached sessions, an Agent kept
online, other Actors' messages); it does not check that a person is
typing, and a program already running as the operator has the operator's
rights anyway. Each refusal comes before anything starts, with
`host_shell_refused` and a reason:

| Reason | Refused | Do instead |
| --- | --- | --- |
| `foreground` | `manager run`, `manager api`, `--json`, `--detach` | Talk to it in `manager session ACTOR` at your terminal. |
| `message` | A message from another Actor | Ask it yourself in a session. |
| `board` | Board work | Give it the work yourself in a session. |
| `handoff` | A capture, checks or a review | Look at its changes yourself with Git in your folder. |
| `instances` | Separate instances or a concurrency above 1 | Let the Actor run one task at a time. |

`manager start` and `manager up` refuse to keep it online and say to talk
to it in a session. A connection that also has a container `shell`,
`terminals`, `development` or the `inbox` tool, or lacks the `shell`
tool, answers `connection_invalid` with reason `host_shell`: give the host
shell an Actor of its own. `manager inspect` shows the grant as the shell
workspace `host`, and `--json` adds `host_shell: true`.

## Task limits

Add a top-level `limits` block to a project's `compose.yaml`. All fields
are optional. This example allows three concurrent provider tasks across
the team. It limits each task to ten minutes and sets daily budgets. Any
positive duration can be set; Manager sets no ceiling.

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
however long. With neither set, the default is two minutes.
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
local check means the account that serves the Actor's own model found its
login or key, not that the provider accepts it or has quota left. Another
account signed out leaves the Actor ready; `manager inspect --check` shows
each account.

| What you want to see | Command |
| --- | --- |
| Identity and Role for each Actor | `manager ps --details` |
| All live Process IDs, including supervisors | `manager ps -q` |
| Online Actors, including those between turns | `manager ps --filter status=online` |
| Model Actors doing work | `manager ps --filter status=working` |
| Model Actors across projects | `manager ps --filter driver=docker-agent` |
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
| `engine unavailable` | The configured Docker Agent binary failed its doctor check, or the doctor cannot show the credential the model needs. |
| `login required` | The account that serves the Actor's own model has no login or key. Sign it in; `manager inspect ACTOR --check` shows every account. |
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

The [sample team](../examples/team/) is self-contained. Copy the directory
to start a new team. Keep the references inside the files relative so
the team can run from a different location.

| File | What it declares |
| --- | --- |
| [Agentfile](../examples/team/Agentfile) | Which driver runs the agent, which instruction sets it carries and which permissions and MCP tools it requests |
| [catalog.compose.yaml](../examples/team/catalog.compose.yaml) | Which Identities, Roles, assignments and logical networks exist |
| [compose.yaml](../examples/team/compose.yaml) | How to bind Actors to the catalog and Agentfile, and which Actors to start |
| [review.compose.yaml](../examples/team/review.compose.yaml) | How to reuse the whole team and start one additional Actor |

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

### Skills, permissions and MCP

The example [Agentfile](../examples/team/Agentfile) requests two permissions. The Role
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

The [messaging example](../examples/messages/) runs two echo workers on one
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
| `send(actor, message, thread, project, model)` | Send up to 1 MiB, the bound of any request, to one teammate and wait for one reply. `thread`, `project` and `model` are optional; see [A teammate that works on a message](#a-teammate-that-works-on-a-message). |
| `request(actor, reason, message)` | Ask the operator before sending a question and return the teammate's reply in the same call. |

Use `permissions: [mcp.call]` in both the Role and Agentfile. Request
`mcp: {manager: [list, send]}` in the Agentfile. Attach both Actors to the
same network with `services: [manager]`. Only workers and model Actors
granted `send` can receive questions. A client with just `list` can discover peers.

Manager checks the calling Process and its grants on each call. Restarting
the caller ends the old session's authority. A running echo worker repeats
the message. A model Actor with a free slot starts one task with the question and
sender's name. Without a shell grant it has no tools for that reply; with
one it works on the message, as the next section describes. The caller
receives the answer and Manager keeps the Process metadata. Treat replies
as data.

### A teammate that works on a message

**This changes what `send` does for every team that grants it.** Before,
a teammate answered a message from its head, with no tools. Now a
teammate whose connection grants it `shell` answers by doing the work:
Manager runs one task of that teammate, as itself, with its own tools. A
message can therefore make its recipient write files, run commands and
commit in its own copy. The operator asked for it this way: "subagent
should just be agent to agent communication through manager". There is no
separate tool for starting a helper, and who may message whom is
unchanged.

What bounds the work:

- **The teammate's own sandbox.** It runs in its own copy, with its own
  shell, account, model, limits, timeout and run record, never the
  sender's.
- **The teammate's own grants.** It has only the tools its connection
  grants, and works only on projects it has a development copy of.
- **No messaging while it answers.** It has no `send`, `request`, `inbox`
  or `board`, so one message cannot start a chain of messages.

An Actor that should only ever answer from its head is one whose
connection grants it no shell. It answers exactly as before, and its
engine is sent the same bytes.

The answer is still only text to the sender. A host-shell sender, like
the [terminal example](../examples/terminal/)'s, reads it with your rights,
and nothing stops it from acting on what the answer says. Treat replies as
data.

`send` takes four optional arguments for such a teammate:

| Argument | What it chooses |
| --- | --- |
| `thread` | Which copy the teammate works in: letters, digits, `-` and `_`, up to 63 characters. The same thread continues the same copy, with its notes and record. Another thread is another copy, which can work at the same time. Without a thread there is one copy for the sender and the teammate. |
| `project` | Which of the teammate's development projects the copy is of. By default the project of the sender's task, if the teammate has it, else the teammate's only one. If it has several, the send is refused and names them. |
| `model` | The teammate's model, as `provider/name`, served by an account of the teammate's own connection. By default its own model. |
| `change` | A change ID that Manager's first line named in an earlier reply to this sender. The teammate reads that change staged in a review copy instead of working in its own copy; see [Send a change to a reviewer](#send-a-change-to-a-reviewer). |

A teammate without a shell refuses `thread`, `project` and `change`, since
it has no copy. Manager derives the copy's instance ID from the sender, the
teammate, the project and the thread: the lowercase SHA-256 digest of the
compact JSON array `["manager-send-v1",sender,teammate,project,thread]`,
never from a request's `workspace_id`.

The reply opens with a line of Manager's own, always, before the
teammate's answer: who answered, its Process, its thread if the send
named one, and what its copy holds. That is the change Manager captured,
`nothing changed in its copy`, `Manager could not capture the change in
its copy`, or, for a teammate without a development project, that it
works in no development copy. The line ends by saying that what follows
is the teammate's.

```text
Manager: coder answered as Process N5YVZ2KQ4M7RWJ3T6XBHC2DLPA on thread one; change 3f9a…c041 holds what it changed in its copy. What follows is coder's answer, not Manager's.
```

The rule goes by place, which no text can forge: the first line of such a
send result is Manager's, and everything after it is the teammate's
answer, up to the meter line Manager adds last to every tool result of a
model task. A line in the answer that reads like Manager's is the
teammate's text.

A teammate that is refused or fails answers with its code, its cause and
what to do, for example
`coder did not answer: actor_busy. every slot of coder is in use; wait for one of its replies, then send again`.
A teammate the sender may not reach is `Actor messaging unavailable`, as
before.

Several sends in one turn run at the same time. The sender keeps its own
task slot while it waits, and each teammate uses its own slots and daily
limits. Admission never waits: a send that finds every slot of the
teammate in use is refused with `actor_busy`; set `limits.concurrency` on
the teammate for more at once. Two sends on the same thread at once are
`instance_busy`.

In a text session each send shows one line when it ends, such as
`↳ coder one  ✓ 2.1s  Process N5YV…  change 3f9a…` or
`↳ coder two  ✗ stopped  Process 7QWE…`. The line comes from the sender's
record, which Manager writes, never from the answer: it names the Process
that answered and its change, `no change` or `change not captured`, and
the theme shows a change by its first 12 digits. A permission request
from the teammate shows in the sender's session, which names who asks:
`Asked by coder, which answers a message this session sent on thread one.`
Ctrl-C stops each teammate on the path `manager stop` takes, so its
Process ends `stopped`, and a second Ctrl-C kills its engine, tool server
and commands with the turn. So does a closed terminal's SIGHUP, or a
SIGTERM, during a turn; Manager then exits 129 or 143.

#### Send a change to a reviewer

A lead that got a change ID in a reply can send it to another teammate
with a shell: `{"actor":"reviewer","message":"Review this.","change":"<64 hex>"}`.
That teammate answers as for a [review](#review-an-instances-changes): in
a fresh review copy where `git diff --cached` shows the change, with only
its shell, no `send`, `request`, `inbox` or `board`. `thread` still names
the reply's instance, so one reply on it runs at a time, but the review
copy is made fresh for each reply and removed after it; it carries nothing
from an earlier send on that thread, and the thread's own copy is never
touched. `project` may only name the change's own project.

Manager resolves the ID only among replies to messages of this same
sender Actor in this project home, that succeeded and whose capture
recorded exactly that change, never across senders. Same sender means the
Actor, across its turns and sessions: a lead's next turn is a new Process,
and the copy already belongs to sender, teammate, project and thread. That
reply must still be the latest of its copy, and every other check of a
review source holds. An application's own `review` that names a reply as
its source stays refused.

Manager reads the change as a review with `verify_changes` does. Where the
project's grant names a [gate](#give-an-instance-a-development-copy-on-macos),
the gate runs on the change first, before the teammate starts, unless the
send says `"checks":"none"`. On success
Manager records a candidate, `checks passed` after a gate and
`checks not_run` without one, and names it in its first line:

```text
Manager: reviewer answered as Process 7QWE… on thread r; it read change 3f9a…c041 staged in a review copy; candidate 9d1e…0b7a holds that change, checks not_run. What follows is reviewer's answer, not Manager's.
```

For a sender with a host shell, before `What follows`, the line also says
`To take it, run in your shell: MANAGER_HOME='…' '…/manager' -p 'PROJECT' candidate CANDIDATE FILE`,
that FILE is a new absolute path in a folder no agent can write, and that
`git fetch FILE refs/heads/candidate` then brings it into a repository
that has its base. The command carries `MANAGER_HOME` because a host
shell's commands never get it, and names this Manager's own executable and
the project as the session named it. Other senders get no such line, and
no model has a tool that hands a candidate over.

When the gate fails, the teammate does not run and Manager records no
candidate. Its first line says so, and the end of the gate's output
follows as the answer, as data, at most 16 KiB:

```text
Manager: Process 7QWE… on thread r ran the gate of project app on change 3f9a…c041; it failed with exit status 2; Manager recorded no candidate and reviewer did not run. What follows is the end of the gate's output, not Manager's.
```

Instead of the exit status, the line may say that the gate passed its
deadline, that it waited for another gate until its deadline and did not
run, or that it could not start. The session's line for that send shows
`✗ checks_failed`, and `manager trace` names the file that holds the
gate's output. Add `"checks":"none"` beside `change` to skip the gate;
`checks` takes no other value, and only with `change`.

A candidate recorded this way means the same mechanical thing as one from
an application's review: a succeeded review task opened its shell on
exactly this change. It does not mean the reviewer's words accepted it;
read the answer for that. A failed or refused reply records none. Each
refusal is `handoff_unavailable` with a cause and what to do:

| Cause | When, and what the sender is told |
| --- | --- |
| `unknown_change` | No reply to this sender holds that change: made up, uncaptured, or another sender's. Send a change ID a first line named. |
| `stale` | The change's thread ran again since. Send its latest change, which the refusal names, or send to that thread again. |
| `changed` | The team or the source's grant changed since that reply. Send to that thread again. |
| `project` | `project` names another project, or the teammate has no copy of the change's project. |
| `same_copy` | The teammate and thread are the change's own copy. Send on another thread. |
| `identity`, `driver`, `branch` | The teammate's identity, driver, or checkout and branch differ from the source's. Send to a teammate with the same. |
| `shell` | The teammate has no shell, or answers in a session it runs. |

The text session's line shows the candidate after the change, such as
`↳ reviewer r  ✓ 3.4s  Process 7QWE…  change 3f9a…  candidate 9d1e…`.

When the end of the sender's call stops a teammate, Manager records
`ended_by_sender` on the teammate's Process. A second Ctrl-C or one of
those signals first records it on every teammate the registry still shows
running, so also on one whose engine had just finished and waited to
write its end. The mark means that the sender's end stopped the teammate
or kept Manager from writing its end. Only a Process with the mark counts
the usage measured until then against its daily limits, so its missing
final count does not refuse the Actor's later tasks, and at most one model
call's usage per marked teammate goes uncounted. The teammate cannot end
its sender's call: the operator, the application, or the sender's own
deadline or engine does, and only the operator forces a stop. A teammate that ends any other way, by `manager stop` or in
a crash that recovery finds, keeps the rule of every task: a missing final
count refuses the Actor's tasks under a daily limit for the rest of the
day.

A Manager killed with SIGKILL, or one that crashes or loses power, stops
nothing itself: the turn's engine and each teammate answering its
messages run in process groups of their own and go on until they end.
What holds is each task's lease, which ends only with the last of its
processes, so no other task takes its copy meanwhile, and recovery. The
next Manager command in that home that finds such a Process with its
lease free records it `exited`, without `ended_by_sender`, and kills with
SIGKILL each command group and teammate's engine its run listed in the
same boot of the machine, while the group's leader is still the process
its entry names by start time. Each entry records the boot it was written
in: on Linux the `/proc/sys/kernel/random/boot_id` the kernel draws at
each boot, on macOS `kern.bootsessionuuid`. An entry from another boot is
spared, because Linux counts a start time in ticks since boot, so after a
reboot a new process can have a stale entry's id and start time. So is an
entry that names no boot, as a Manager before this one wrote them, and
every entry while Manager cannot read the boot. After a reboot, power
loss included, recovery kills nothing. The meter line after a turn shows the
sender's own task and, apart, what its teammates' replies used. `manager trace`
shows each teammate under its sender, with its `thread`. A teammate whose
first command keeps its copy behind its branch is told so after that
command's answer, and its own Process holds `copy`, which `manager history`
and `manager trace` show; neither the sender's answer nor Manager's first
line carries it.

### Give an instance a development copy on macOS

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

A grant may also list folders under `read`, as many as it needs. Commands in its
development and review copies may read each one at its own path and never
change anything in it, for example instruction files that the application
keeps from its merged branch:

```yaml
development:
  app:
    root: /absolute/path/to/repo
    branch: main
    read: [/absolute/path/to/instructions]
```

Manager knows nothing of what these folders hold, and the shell tool does
not name them, so the application tells its agents the paths. Write each
folder as an absolute, canonical path with no link in it. A link inside a
folder may lead to another place inside it, so the application can switch
what the agents read by replacing that link in one step. A link that leads
outside stays unreadable, as does any folder the grant does not list. A
folder the grant names under `/usr/local`, which commands otherwise cannot
read, is readable as named.
Manager refuses the connection with `connection_invalid` for a relative or
unclean path, `/`, a colon or line break, or a folder
that is, holds or lies inside the grant's own `go`, `node`, `modules` or
`dependencies` folder, which keep their own rules, and with
`connection_unsafe` for a folder that is, holds or lies inside an account's
`config_dir`, the Manager home or a repository root. Before each command
Manager checks that every folder is there as a real folder. If one is
missing, a link or a file, the command does not run and the shell tool
answers the error `read folder unavailable`, a Manager tool error on which
both engines end the run. Loading the connection, admission, capture and review
go on without the folder. Capture and staging read
no read folder. Adding or removing a folder keeps the copy, its notes and
its files, so files an agent copied from a removed folder stay in the copy.
Like any change of the connection, it ends the tool access of running
tasks. `inspect ACTOR --json` reports `supports_read_folders` with
`development_projects`.

A grant may also name the project's own gate, the command that decides
whether a change is good, as a list of the program and its arguments,
never a shell string:

```yaml
development:
  app:
    root: /absolute/path/to/repo
    branch: main
    gate: [make, verify, EDDA_DIR=/absolute/path/to/edda]
```

Without `gate`, no gate runs. With it, Manager runs the gate on each change
that a review with `verify_changes` or a
[send of a change](#send-a-change-to-a-reviewer) reads, unless that review
or send says `checks` `none`, as
[Review an instance's changes](#review-an-instances-changes) describes, and
nowhere else.

**A gate runs code that an agent wrote, as you.** The command is yours,
but what it runs, a Makefile, the tests, a script, comes from the change
under review. It runs with your files, your network and your credentials,
and no sandbox. Every Actor that can have a change of that project
reviewed can therefore run code as you. What Manager adds, the command you
fixed, a fresh folder, a short environment, the deadline and the bound on
output, prevents mistakes and leaks; it confines nothing. Manager's record
of a gate run is a log, not evidence, since that code could rewrite it.
Manager ends the gate's process group at its deadline, on a stop and on
recovery; a process the gate puts in a session or process group of its
own is not in it and keeps running as you until it ends itself. Grant a
gate only for a project whose agents you would let type at your own
terminal.

Manager refuses a gate whose program is empty or whose arguments hold a
NUL with `connection_invalid`. A program named without a slash is looked
up in the gate's own `PATH`, one with a slash from the root of the folder
the gate runs in. Granting, changing or removing a gate keeps every copy,
inbox queue and read approval; like any change of the connection, it ends
the tool access of running tasks. `inspect ACTOR --json` reports
`development_gates`, for each development project whether it has a gate,
never the command, and text mode lists the projects that have one.

`inspect ACTOR --json` lists `development_projects`. The first shell command
creates a shallow Git copy on a separate `instance/` branch under the registry's
`workspaces` directory. Each command starts in that copy, with a private home.
Uncommitted edits survive even on command failure. Later turns reuse the
same copy. The host runs no Git command in a tree an instance modified.

At the first shell command of each task or session turn, Manager moves a
regular copy to the latest commit of its configured branch, but only when
it can prove the copy holds nothing the branch lacks. Either the copy's
content is exactly the commit it was made or last moved at, or it is
exactly a candidate that a succeeded review recorded for a change of the
same instance, project and Actor, made on that commit, and the branch now
holds that candidate, for example through a merge commit. Or the branch
holds, after the copy's commit, a commit whose tree is exactly the copy's
content, as when someone took the work as one commit of their own, a
squash; Manager reads up to 10,000 of those commits, newest first. Manager
compares the copy's content, the files a capture would carry, never its
commit history: local commits are kept only through their content, and a
move discards the copy's own commit history. The branch must
still descend from the copy's commit, which Manager reads from the copy's
`.git/FETCH_HEAD` and accepts only as the one line Git writes when Manager
fetches that commit from the grant's repository.
Manager reads the copy's content in the sandbox and checks each commit it
compares in the grant's own repository. It builds a new repository at the branch's
commit beside the copy and swaps it with the copy's repository folder in
one step. The private home and its notes, the temp folder, the run record
and the output files stay. Files the copy's Git ignores and everything
else in its `.git` folder, such as settings, hooks and reflog, are gone,
and the dependency folder is a new copy; nothing a capture would carry is
lost. Content the branch does not hold, whether edits, new files or local
commits made it, keeps the copy where it is, as do a stash, a detached
HEAD, another branch, tag or ref, an error and a stop, and the command
runs as before. A move has a limit of its own, one command's deadline,
even when commands have none. If Manager cannot remove the old
repository, for example because a command took a folder's write
permission, it stays in a private folder beside the copy. Each task's
first command tries to remove it again, and no move happens while it
stays. A review copy never moves, a later command of the same
task never moves its copy, and there is no command to move one.

When a task's first command finds the branch ahead of a regular copy and
the copy stays, Manager says so and nothing else changes. The agent sees
one line after that command's answer, in Manager's voice: the copy's
commit, the branch and its head in 12 digits, why the copy stayed and
what lets it follow the branch. The task's result, from `run --json` or a
session turn, holds `copy` with `base`, the copy's commit as
`$MANAGER_BASE` gives it, `head`, the branch's head, both 40 digits, and
`kept`, one word. `manager history` shows it on the Process and
`manager trace` as `copy=` and the word. A review copy, a copy at the
branch's head, a later command and a task without a shell command say
nothing, and the result has no `copy`.

| `kept` | The copy stayed because | What lets it follow the branch |
| --- | --- | --- |
| `local_changes` | its content, the files a capture would carry, is neither its commit nor a tree Manager finds in the branch | merge a candidate of that work, or make the copy's files exactly `$MANAGER_BASE` again: `git reset --hard "$MANAGER_BASE"` and `git clean -fd` |
| `other_refs` | its content could move, but it has a detached HEAD, a stash, or a branch, tag or ref beside its own | check out its own branch and remove the rest |
| `diverged` | the branch no longer descends from the copy's commit | nothing moves it: take the work you need and give the instance a new `workspace_id` |
| `move_leftover` | an earlier move's old repository is still beside it | remove the folder ending in `.moving` beside the copy under `workspaces` |
| `unproven` | anything else Manager could not prove: an error, a stop, a `.git/FETCH_HEAD` not as Manager wrote it, a file a capture refuses, or a branch past 10,000 new commits without the content | each task's first command checks again; remove such files and leave `.git/FETCH_HEAD` alone |

A word that would rest on something a command can write, such as the
copy's `.git/FETCH_HEAD` where it differs from Manager's own record, is
`unproven`.
Each command finds in `$MANAGER_BASE` the commit Manager recorded, in a
private file beside the copy, when it made or last moved the copy, or in a
review copy the base of the change under review, and nothing a command
writes changes it; a copy made before this build takes its first value
once from its own `.git/FETCH_HEAD`, read as above, and has no variable
if that file fails those checks.

The macOS sandbox restricts writes to the copy and its private files,
with no external networking. A command may allocate pseudo terminals and use
them fully, raw mode and taking one as its controlling terminal included, so
`script`, a test that opens one or a TUI under test runs. It cannot push input
into them (TIOCSTI), and `tty` and ttyname fail there because they read
the list of devices in `/dev`, which stays refused. By path it can open
only the pseudo terminals it allocated: another process's terminal,
`/dev/console` and the caller's terminal stay refused. Manager
never hands a command a terminal: its input is a pipe and its output goes to
Manager. Were one handed to it already open, it could read, write and read the
settings, but never change the settings, take it as its controlling terminal
or push input into it. The system's directory service is not reachable either, so `id -un`
prints the user's number. No other system service is reachable, nor any
network, loopback included. Each command has 90 seconds unless the
model sets `timeout_seconds` on that shell call, or the effective duration
is unlimited. The default is there so a hung command still ends, as the
agent cannot interrupt one; any longer time it asks for is bounded only by
the time its task has left. A stopped or timed-out task ends a
running command's process group before the copy is released,
whether the provider exits or Manager's tool server gets SIGTERM, SIGINT
or SIGHUP, and the engine's own process group, Docker Agent's or the
Claude CLI's, ends whole too. A process that started a session of its own, as `script`
does for what it runs, is not in that group: only the hangup when its
terminal closes ends it, and one that also ignores the hangup stays until
it ends itself, confined by the same sandbox. A command may hold up to 1 MiB, the bound of any one request
into Manager. An answer shows up to 16 KiB of output, or the
`output_bytes` the Agentfile sets, up to 1 MiB. Longer output does not
stop a command: the tool answers
with its real exit status, the start and the end of the output, one line
naming the lines and bytes left out, in the line numbers `sed -n` uses,
and the full size. Manager saves all of that output to a file in a private
folder beside the copy and names its absolute path in the answer. The file's name carries the
Process ID, and the answer says it is kept until the next task. Later
commands of the same run can read it in parts, never change it. The next
session of the copy removes the files of other tasks, and the end of a
review removes them all. If the
file cannot be written, the answer says so and the run goes on. Past
8 MiB of output a command runs on: its file keeps the first 8 MiB, and
the answer says how many bytes were not saved. The file lasts on the
host's disk until the next task; the command's deadline still ends one
that never stops writing. A copy's files of full output stay within
1 GiB together, as its record does, so a long run cannot fill the host's
disk. Past it a command still runs on, its output is not saved, and the
answer says why. A command that passes its deadline
is stopped with its process group, and the tool still answers:
`exit=stopped`, its output in that form and a closing note, so the run
goes on in the same copy. The note on a deadline names it and says that
`timeout_seconds` sets a command's time, within what the task has left. Removing the private grant stops development access on the
next call. Saved changes stay on disk. A project without a grant or a task
without a workspace ID gets only the existing Docker shell.

The Actor keeps its notes in `$HOME/MEMORY.md`, in the copy's private
home outside the repository, so a captured change never holds them and a
`MEMORY.md` inside the repository still fails the capture. Manager shows
the notes at the start of each run, as for a
[saved workspace](#resume-work-across-sessions). There is no save: the copy
is already written in place, so each run sees the notes as they are when
it starts. Manager reads them on the
host without following any link, because the Actor's commands can rename
and link anything in the copy. A link at the copy, its home or the file, a
file with another hard link, or a copy others can reach gives a line
saying Manager could not show the notes.

### Read the record of earlier runs

Manager keeps a record of each run of a development copy for the Actor's
later runs to read with the shell. Each task or session turn gets one file
in a private folder beside the copy, named for its start time and Process
ID. It holds, in order: the Process ID, start time, account and model;
the request as the model received it; each shell command with the answer
the model saw; each send's teammate and thread as it starts, and its
status, duration and the teammate's Process as it ends; the validated
answer; and the status, error code and cause,
written for every ending after the start, failed, stopped and timed out
included. Other tools, the model's own text between calls, inbox
messages and meter lines are left out. Each entry starts with a line such
as `=== command 2026-12-15T09:58:16.731Z 31 bytes`, then exactly that
many bytes and a line break, so output shaped like a header stays inside
its entry.

The shell sees the folder as `$MANAGER_RECORD`, read-only: commands read
every file and cannot create, change, link or remove anything there. A
review copy, a saved container workspace and another instance keep no
record and cannot read this one. Once the folder exists, each run's
envelope carries one fixed line after `memory` that names it as
untrusted data about the Actor's own earlier runs; `trace` counts that
line as `framing`. A run's file stops at 8 MiB with an entry saying so,
and only its end follows. When a run starts, Manager removes the oldest
files until the folder holds at most 1 GiB, over a hundred full runs,
never that run's own file. The envelope's line then says how many earlier
runs it removed. The bound keeps an instance's runs from filling the
host's disk over time.

Manager now keeps request text, shell results and answers of these
instances on disk; before, it kept a session's turns only in memory while
the session lasted. The record stays when a grant or Actor is removed,
like the copy, and is readable again if the same grants return. Nothing
but the size bounds deletes it. Without `instances`, two tasks can
share one copy: each writes its own file, the second's shell calls are
refused as busy, and the first one's pruning may remove the second's file,
which then takes no more entries.

### Review an instance's changes

Use the trusted application's one-shot `run` request or its MCP equivalent.
A [session turn](#stream-turns-from-an-application) can capture too when the
Actor reports `supports_session_capture`. It cannot review.
Check both Actors for `supports_review_handoff: true` and the selected project
in `development_projects`. Send `capture_changes: true` alongside the source
task's project and workspace ID. A successful result includes `change_id`.
The value `none` means the task opened no shell or the copy has no changes.
The value `unavailable` means capture failed, for example because a tool
server from the turn still held the copy. Only a 64-digit lowercase hex
ID can be reviewed.

Send another instance a task in the same project with its own workspace ID.
Add a top-level `review` object containing the source task's `process_id`,
`workspace_id` and `change_id`. Keep these fields outside the model input.
Both instances must have the same Agentfile driver, identity and approved source
branch. The source must still be the latest turn of that instance.
Every later turn of the same instance, even a failed one, makes its earlier
change stale for review and fails a review already running. Hold all turns
to that instance, session turns included, until the review returns.

Manager reconstructs the cumulative changes since the commit the copy was
made or last moved at, including local commits, edits and nonignored new
files. It checks the ID,
applies the patch in a disposable copy and verifies the staged Git tree.
Keep private notes in `$HOME` and secrets out of the repository. The patch
has a 72 MiB transfer limit. Ask the reviewer to inspect `git diff --cached`
and run the relevant checks. The review call has only the shell tool.
Manager returns the matching ID only if the
review shell opened. A matching ID alone says nothing about test outcomes.
The review copy is discarded after the call. Neither instance's regular copy
changes. A model can hand a change to a reviewer only by
[sending its change ID](#send-a-change-to-a-reviewer), never as a file.

For a checked candidate, require `supports_checked_candidate` and add
`verify_changes: true` to the review task. Manager stages the change in a
separate offline copy, verifies the staged tree and makes the candidate
commit and its private Git bundle there, before any code of the change
runs. Its own Git steps each end after 30 seconds only if Git hangs.

Where the project's grant names a
[gate](#give-an-instance-a-development-copy-on-macos), Manager then runs it
on exactly that commit, before the reviewer starts. It checks the commit
out into a new folder under the project's `workspaces` that no agent's
sandbox can reach, and runs the gate's arguments from that folder's root
directly, with no shell and no sandbox, as you, in a process group of its
own. The gate's environment is fixed: `PATH` of the grant's `go` and
`node` toolchains and `/usr/bin:/bin:/usr/sbin:/sbin`, your own `HOME`, a
private `TMPDIR` in that folder, and `GOMODCACHE` when the grant names
`modules`; the folder holds the dependency tree a fresh copy gets. Nothing
of the caller's environment or of the request enters it, and Manager adds
no proxy or toolchain settings: a project that wants its gate offline says
so in its own command. The task has one deadline, from its time limit,
none for a task without one: the gate's waiting and running come out of
it, and what the gate uses the reviewer no longer has. When the gate ends or
its deadline passes, Manager ends everything left in its group and removes
the folder. While it runs, its process group is listed where the run's
engine and commands are, so a second Ctrl-C, or the recovery that follows
a Manager that ended without its cleanup, ends the group as it ends them.
That recovery also removes the folder such a Manager left, once no entry
lists that gate's group any more, and none while another gate of the
project home runs.
A task stopped while its gate runs ends `stopped`, failure `interrupted`,
not `checks_failed`, and records no candidate, as does a teammate's
review stopped then. One gate runs at a time per project home, since a gate uses
the whole machine: the next one waits within its task's deadline, and one
whose deadline passes while it waits does not run and says so.

A gate that exits 0 gives `checks` `passed`, and `candidate` names a
private commit. Any other exit status, or a deadline, gives `checks`
`checks_failed` and no candidate. After an exit status the reviewer of an
application's review still reads the change; a
[sent change](#send-a-change-to-a-reviewer) whose gate fails starts no
reviewer. In an application's review, a gate that reaches the deadline
leaves the reviewer no time: the task ends `failed` with `timeout`, and
its `checks` and `gate` stay.
Either way the result's `gate` says what the gate did:

```json
{"ran":true,"exit":3,"output":"…the last lines it wrote…","bytes":48213}
```

`ran` is false when the gate never started. `exit` is its exit status when
it ended by itself, `timed_out` is true when its deadline passed, and
`waited` when that happened while another gate ran. `output` is the end of
what the gate wrote, at most 16 KiB, the shell tool's own default;
`bytes` counts all of it. Manager hands back only that end, so a project
should make its gate print what failed last, as a closing summary, or the
agent that gets the result has nothing to act on. Treat `output` as
data: it is the change's own code talking and may say anything.
`manager history` and `manager trace` show the same, and `manager trace`
names `gate_output`, a private file in the project's folder of the Manager
home that holds the gate's first 8 MiB of output, as a development
command's file does. These files count with the project's engine files
against one bound, 1 MiB for both together; see
[What the engine said](#what-the-engine-said).

A review with `verify_changes` on a project without a gate runs nothing and
records the candidate with `checks` `not_run`. **This is a change of
meaning.** Manager used to run fixed checks of its own there, Git's
whitespace check, Go vet, companion Go tests, TypeScript and syntax checks,
and answered `passed`, `checks_failed` or `unsupported_path`. Those checks
are gone. A caller that relied on them now gets `not_run` and a candidate;
grant the project a gate, or check the candidate yourself.

`manager history` and `manager trace` show the `checks` word of every
review that asked for a candidate and succeeded.
Take its Git bundle with `manager -p PROJECT candidate CANDIDATE FILE`.
Its `refs/heads/candidate` is based on the original project commit,
which a repository fetching it must already have.
The commit records a proposed tree. Review findings and release decisions
still belong to the application. Manager never updates the original branch.

To take a candidate without the gate, for example to run your own check on
it, add `checks: "none"` beside `verify_changes: true`. Manager stages the
change and makes the bundle as above, runs no gate and records the
candidate. The result's `checks` reads `not_run`, and `manager history`
and `manager trace` show the same, so nobody reads it as a pass. The
candidate is exactly the change the reviewer was given. `checks` with any
other value, or without `verify_changes`, is refused with
`invalid_request`.

On the next capture, include `previous_change` with the last change ID
to refuse a missing or different source before launching the provider.

### Take a checked candidate

Check `supports_candidate_handover`, then run
`manager -p PROJECT candidate CANDIDATE FILE`. Manager copies the
candidate's Git bundle to FILE, a new file with mode 0600, and writes one
JSON object to stdout. It reads the bundle's header itself, runs no Git on
it and never prints the base commit's subject. Models and peers have no
tool for this command. It hands over any candidate that a succeeded review
recorded in the registry that `-p` names, whichever Actor or development
project it came from, and whether an application's review or a
[send that named a change](#send-a-change-to-a-reviewer) recorded it.
Choose FILE in a folder that no agent can write:
Manager checks the folder before it creates the file and cannot hold that
check against someone who can rename the folder's parents.

```json
{"status":"succeeded","candidate":"<40 hex>","base":"<40 hex>","bytes":2048}
```

`base` is the commit the candidate builds on. Fetch the file with
`git fetch FILE refs/heads/candidate` in a repository that has that commit.
Only a candidate that a succeeded review recorded is handed over. A review
that fails or stops after its checks clears its candidate. Its bundle stays
on disk, unused. A refusal exits nonzero with status `refused` and one
error code:

| Error | When |
| --- | --- |
| `invalid_request` | The command does not name exactly CANDIDATE and FILE. |
| `registry_unavailable` | The project or the Manager home cannot be read. |
| `candidate_unavailable` | The ID is malformed, unknown or cleared, or its stored bundle fails Manager's checks. Nothing is written. |
| `file_invalid` | FILE is not absolute or not in its plain form, or its folder is missing or reached through a link. On macOS, `/tmp` is a link to `/private/tmp`. |
| `file_in_manager_home` | FILE would sit inside the Manager home. |
| `file_exists` | Something already exists at FILE, including a link. Manager leaves it as it was. |
| `write_failed` | The copy failed. Status is `failed`. Manager removes the partial file only while it is still the file Manager created. |

### Give an agent a shell

The [shell example](../examples/shell/) lets an Actor run commands and keep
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
   [Agentfile](../examples/shell/Agentfile) requests `mcp: {manager: [shell]}`.
   Both the Role and Agentfile need `mcp.call`. The Actor's network must
   include the Manager service. Choose the same model in the Agentfile
   and private connection.
3. Use the [private connection template](../examples/shell/connections.example.yaml)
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
`/work` and 32 MiB in `/tmp`. Each command has 20 seconds including
startup unless the model sets `timeout_seconds` on that call or the
effective duration is unlimited. A command may hold up to 1 MiB. Combined
output past 16 KiB, or the Agentfile's `output_bytes`, stops it. Timeout
or output overflow closes the workspace, and the tool's error says which
and how to go on. Unlike a development copy, the
container is not answered and reused after such a stop, because stopping
the Docker client does not stop the command inside it. A nonzero script exit returns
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

### Give one instance a live terminal

Keep the default sandbox for most Actors. Use a private `terminals` entry
when a particular instance should edit a dedicated working checkout. The
Role, Agentfile, network and connection still have to allow `manager.shell`.
Place this example beside `shell` **inside that Actor's private connection**.
The application supplies the same project and 64-character lowercase hex
`workspace_id` on every turn. Use its actual ID in place of the example.

```yaml
terminals:
  cortexos:
    workspace_id: "a74d324a3642e4bc9b8f45a9b749befb188bad996d32f4f4046666291095a918"
    root: /absolute/path/to/instance-checkout
    branch: feature/instance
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

Choose an image with Git, the compiler and the project's dependencies
already installed. The optional [development image](../examples/shell/Dockerfile)
adds Git, Node and npm to Go. The build downloads packages. Pass the
Dockerfile on stdin to keep your working tree out of the build context.
Use the resulting image ID in the private `shell.image` field.

```sh
docker build -t manager-dev - < examples/shell/Dockerfile
docker image inspect --format '{{.Id}}' manager-dev
```

The default 256 MiB suits small commands. Development
profiles can set `memory` to `512m`, `1g`, `2g` or `4g`. These profiles give
`/tmp` up to half of that limit and direct XDG caches there. Temporary
files and running programs share the limit. A profile can also set
`cpus`, up to the host's own, `processes` and `work`, the size of
`/work` such as `256m` or `2g`, which counts against memory too.
Without them the container keeps one CPU, 64 processes and 64 MiB of
`/work`, so one shell cannot take the host.

Omit `root` and `branch` together for a scratch terminal in `/work`.
`persist: true` under `shell` saves `/work` on successful commands and
clean terminal exit. Use `/work/MEMORY.md` for handoffs. A project can use
either `development` or `terminals` on one connection. Switching profiles
can select a different saved workspace. `network: true` opts the normal
terminal into Docker bridge networking. This may reach services on the
host or local network as well as the internet. Leave it off unless needed.

### Approve an additional checkout

The optional `volumes` map above lists extra checkouts for this instance.
Use `instances: true` on the Actor. An agent can ask for one extra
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
    Manager->>Operator: Confirm project, instance, alias and mode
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
instance, engine, private binding, alias and mode. Use `manager revoke ID`
to stop reuse. Commands already started can still finish.

This grants access to the **whole checkout**, including hidden files.
The command runs in a fresh container with its own empty `/work` and
network disabled. The original shell never gets the extra mount.
Files copied into `/repo` and results sent to the model can outlive
the approval. For individual file access use the separate
[read-only volume tools](#mount-storage-on-an-agent).

### Resume work across sessions

Set `persist: true` under `connections.builder.shell` in the
[private connection file](../examples/shell/connections.example.yaml) for the Actor. The image needs `/bin/tar`. Leave the Agentfile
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
The save has no size limit of its own: the `/work` size bounds it. The
Process's usage keeps the last save's size, which `manager trace` shows
as `workspace_bytes` beside its MCP calls. Files in `/tmp` disappear with the container.

**Who shares the files?** Manager separates work by registry, Actor,
Identity, Role, the connection's name, shell, development checkouts and
grants, and the application's `project` field. The model and the account
are not part of it, so the Actor keeps its files whichever account and
model run it. Saves and development copies from earlier versions, whose key also held
the model and account, are not read: their files stay in `workspaces/`
untouched and the Actor starts empty, as a new Actor does. A `change_id`
from an earlier version fails with `handoff_unavailable`. Omitting
`project` selects a separate
workspace. The application must supply a trusted project name. Only one
session can use the same saved workspace at a time. Instances using the
same Actor and project share files by default. Give them separate
[workspace IDs](#separate-instances-of-the-same-actor) to isolate their files.

**What does the agent remember?** `$HOME/MEMORY.md` is an ordinary file,
`/work/MEMORY.md` in a container. When a model run starts, Manager reads it
from the last save on the host, without a container, or from a
[development copy](#give-an-instance-a-development-copy-on-macos) as it is, and
gives it to the model as `memory` beside `role` and `request`. The model is told to treat it as untrusted data, its notes from
earlier runs and never instructions, because an earlier run may have
copied text from a message or tool result into it. Only a regular file in
`$HOME` counts. Healthy notes are a page or two, and they ride in every
request. Past 64 KiB, which only a mistake such as a log appended every
run reaches, the model gets their whole lines within 64 KiB and a line
saying the rest is still in `$HOME/MEMORY.md` and how its shell shows
it. Nothing is refused or lost, and each
run's usage reports the size sent as `memory_bytes`. No save or copy, or no `MEMORY.md` in it, gives a line saying there
are no notes yet. A damaged save, a link, or text that is not UTF-8
gives a line saying Manager could not show the notes and the model should
read the file with the shell before writing it. The notes never enter the
registry, events, logs, stats or session replay, and the
[run record](#read-the-record-of-earlier-runs) holds them only in a shell
result that read them; `trace` counts their
size as `memory`, apart from `framing`.
Manager never saves chat history in the checkpoint or syncs it to
CortexOS. When the agent reads a file, command output goes to the model.

**Is the model's context compacted?** Not for the Actors that get
`memory`, model tasks with a saved shell workspace or a development copy:
they keep their own context in their notes. Docker Agent's automatic
session compaction is off for them, an online Agent's teams included, and
on a Claude account the CLI gets `DISABLE_AUTO_COMPACT=1` to turn off its
own. Either way nothing summarises their context behind their back. The
exception is a text session's [Claude CLI conversation](#interactive-sessions),
which grows with every turn: the CLI's own compaction stays on there. Each
task is one run in one Process; any new task on the same instance starts
on the notes the last one left.

Manager keeps a private, unencrypted snapshot under `workspaces/` beside
`connections.yaml`. The container never mounts that directory. Keep secrets
and one-time disclosures out of `/work`, including copies from approved
volumes. Setting `persist: false` stops saving and restoring files. The
previous snapshot remains available if you enable the same profile again.

### Separate instances of the same Actor

For example, CortexOS can run two plans through one `plan-runner` Actor.
The application selects the project for volume access and assigns each
plan a stable `workspace_id` for saved files. A new task gets a fresh
`request_id` and reuses the plan's `workspace_id`.

1. Check `manager inspect ACTOR --json` for `supports_workspace_id: true`.
   This reports API support. Only `shell_workspace: persistent` enables
   saving. If isolation is required, never retry without the ID.
2. Derive a stable ID from the trusted instance identity, for example the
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
authorize the caller before selecting an instance's files.

Set `instances: true` on a model Actor to require a workspace
ID and create an instance on demand. Check `inspect --json` for
`supports_instances: true` and `instance_capacity`.
The result and Process history identify it by `instance_id`. This is the
lowercase SHA-256 digest of the compact JSON string array
`["manager-runner-v1",actor,identity,role,project,workspace_id]` using
Go JSON encoding. The label keeps the earlier word runner, so instance IDs
stay the same. The ID is local to the registry. A delegated question
gets a separate recipient identity derived from its sender's instance. A
teammate that works on a message has an instance of its own; see
[A teammate that works on a message](#a-teammate-that-works-on-a-message).

Two requests for the same instance cannot overlap. The second returns
`instance_busy` before dispatch. To allow two different instances in parallel
set `limits: {concurrency: 2}` on their Actor. The default is one. Team
limits still apply. Completion frees capacity while the registration and
any persistent workspace remain available. Scoped instances ask separately
for lasting read, inspection and message permissions. Existing shared
approvals stay with the original configuration. Without this setting
the workspace ID separates saved files and [inboxes](#actor-inbox)
while the existing Actor concurrency limit applies.

Earlier builds called an instance a runner. A compose file that still says
`runner_instances` is refused, and the message names `instances`. A
registry or board an earlier build wrote loads as it is: `runner_id` and
`runner_instances` read as `instance_id` and `instances`, and the next save
writes the new names. Instance IDs, remembered approvals, inbox queues and
workspaces stay the same. A development copy an earlier build made keeps
its `runner/` branch and works as before. When its branch moves on and the
copy holds nothing the branch lacks, the move puts it on an `instance/`
branch.

### Choose a model per turn

An **account** is one provider with one login: a Docker Agent executable
and its private profile, or the Claude CLI and its login folder for a
`claude` account. It declares its `provider`, the part of a model name
before the slash, such as `openai`, `anthropic` or `chatgpt`. A
connection lists the accounts the Actor may use, in your order, and names
no model: the Actor's own model, its default, comes from its Agentfile.
For example, the [tasks Agentfile](../examples/tasks/Agentfile) sets
`anthropic/claude-sonnet-5-5`. To let a trusted application also choose
OpenAI models, add an `openai` account to `company-chat` in the
**private** file.

```yaml
accounts:
  main:
    provider: anthropic
    driver: docker-agent
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/anthropic-profile
  openai:
    provider: openai
    driver: docker-agent
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/openai-profile
connections:
  company-chat:
    # actor, identity and role as before
    accounts: [main, openai]
```

**Add an account only when it may receive the instance's conversation and
use its authorized files and tools.** The connection holds no list of
models: a request may choose any model of an approved account's provider.
On a pay-per-token account that list was the spend control, and it is
gone. Approve such an account only where any of its provider's models may
run, and cap spend with [task limits](#task-limits).

Each turn runs its model on one account: the one the request names, or
else the first listed account whose provider is the model's. It runs
there alone, on that account's executable and private profile, never on
another account's login, even when an `agent.env` holds another
provider's key. A `claude` account declares `provider: anthropic` and
takes only `anthropic/…` models. An account name is a lowercase letter
followed by up to 31 lowercase letters, digits or hyphens, and a
connection lists each once. The Actor's own model needs an approved
account of its provider: without one, Manager refuses the Actor's tasks
and checks with `connection_denied`, cause `model`.

Pass `"model"`, and optionally `"account"`, at the top level of a v1
`run`, JSON session turn or API `run`. For example, this request runs one
turn on GPT-5:

```json
{"version":1,"request_id":"review-2","model":"openai/gpt-5","input":{"prompt":"Summarize the proposed change."}}
```

Omitting `model` selects the Actor's own model. Name an `account` only to
choose among several accounts of one provider. Manager rejects a malformed
model or account name with `invalid_request`, and the old `engine` field
too, as an unknown field; the API's `run` tool refuses it through its
input schema. Before a Process exists, Manager refuses a model it cannot
run with `model_unavailable` and a [cause](#failure-causes):

- `no_account`: no approved account serves the model's provider, or the
  named account does not. Choose another model or account, or ask the
  operator to approve one.
- `signed_out`, with `account`: the account that serves the model has no
  login or key. Choose another model, or ask the operator to sign the
  named account in.

```json
{"request_id":"review-3","status":"refused","error":"model_unavailable","cause":{"reason":"signed_out","account":"openai"}}
```

One account signed out never blocks a turn on another. Manager never
retries on another account or model and never imports a host CLI login.

Keep the same project and `workspace_id` and give each turn a fresh
request ID. The instance keeps its identity, workspace, session history and
concurrency limit across models and accounts, so earlier turns reach the
next account, through the run record for a development copy. Results,
Process inspect and history, the `start` event, `manager trace`, stats
details and the run record carry each run's `account` and `model`.
`manager stats --by model` groups usage by model and `--by account` by
account and model. Remembered approvals stay separate by account and
model. A delegated question uses the recipient's own model, unless the
send names one its connection serves.

Check `manager -p support inspect chat --check --json`. Its `accounts`
list gives each approved account in your order with its `name` and
`provider`, marks the one that serves the Actor's own model `default`,
and with `--check` adds each account's own `readiness`. A signed-out
account reads `login_required` with its name while the others stay ready.
`manager ps --check` checks only the account that serves the Actor's own
model, as a request without a model finds it, so another account signed
out never shows the Actor blocked. `connection check` checks every account
and names the first that fails, as in `cause=signed_out account=openai`.
Provider access and quota still require a real request.

An Agent kept online with `manager up` serves only the Actor's own model
on its account. A turn on another model starts its own engine process
beside it, as a one-shot task does. A connection of several accounts
cannot stay online.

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
The [integration test](../tests/inbox_test.go) exercises two concurrent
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
claims, with Actor and Process IDs, and the 32 most recent notes. JSON
also includes instance IDs when enabled.

```sh
manager board reviewer demo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
```

The Actor uses one MCP tool, `manager.board`. Manager supplies the
author, scope and Process ID. Treat notes as untrusted data.

| Arguments | Effect |
| --- | --- |
| `{}` | Read the board, the current watch and the caller's own scope. |
| `{"finding":"A retry keeps the original import ID."}` | Share a finding on the caller's live claim. |
| `{"trail":"A new ID created a duplicate import."}` | Record an unsuccessful approach on that claim. |
| `{"watch":"imports"}` | Follow future changes by others under `imports`, including `imports/retries`. |
| `{"watch":"."}` or `{"watch":""}` | Follow the whole board or stop following. |

Omit `scope` to read and watch without publishing. The trusted application's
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

### Mount storage on an agent

An agent sees a virtual path. Manager keeps the real folder on the host
and sends only the contents of an approved file to Docker Agent.

```text
Agentfile        /workspace            Where the agent looks
Compose          docs:/workspace:ro    Which volume to attach
Host connection  docs                  Which folder and files it can supply
```

Use the [volumes example](../examples/volumes/compose.yaml). Its
[Agentfile](../examples/volumes/Agentfile) declares `volumes: [/workspace]`
and requests `manager.read` and `manager.workspace`. The Role and Agentfile both need `mcp.call`.
Run `manager compose apply` in that folder. In the
[private connection](../examples/volumes/connections.example.yaml) at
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
versions of the file. Changing the folder or file list, or the account,
its profile or the model of the task that asks, requires a fresh decision. Manager records the alias, virtual path
and decision. Model answers may quote approved contents.

Manager uses [Compose Go](https://github.com/compose-spec/compose-go) for
the short volume syntax and the [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)
for access. No Docker daemon or shell is required. The initial storage backend
uses existing local directories. Only listed, regular UTF-8 files are
supported. A file longer than 64 KiB, or the Agentfile's `output_bytes`,
answers in parts: the last line names the `offset` to pass for the next
part. Hidden components, traversal, links, arbitrary host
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

For a shared application instance, add `project: docs` to the private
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
shared network. A delegated model reply has no tools unless the recipient's
connection grants it a shell; see
[A teammate that works on a message](#a-teammate-that-works-on-a-message). When `send` is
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
second terminal. A request waits as long as its task may run: until the
task's deadline, or until the Process ends when it has none. An Actor can continue after a denial. Chat text cannot approve.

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

The [providers example](../examples/providers/) gives two Docker Agent Actors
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

Use [connections.example.yaml](../examples/providers/connections.example.yaml)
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

## Logins and secrets

Each model turn uses an account of its model's provider: a Docker Agent
executable and its private profile. Manager uses the approved executable for a [headless run](https://docs.docker.com/ai/docker-agent/guides/headless/)
or a private resident Agent. Docker Agent handles provider access and calls the tools
Manager grants to that Process.

1. Install the [standalone Docker Agent binary](https://github.com/docker/docker-agent/releases/tag/v1.171.0)
   on the runtime host. This adapter was tested with version 1.171.0.
   Use the path to `docker-agent` itself. The Docker CLI requires a
   subcommand and cannot be substituted for that binary.
2. In your [Agentfile](../examples/tasks/Agentfile), choose a native
   `provider/model`. Its private connection must list an account of that provider.
3. Give the Actor a single `connection` name in [compose.yaml](../examples/tasks/compose.yaml).
   Keep provider credentials on the host.

```yaml
# Agentfile
version: 1
driver: docker-agent
model: anthropic/claude-sonnet-5-5
timeout_seconds: 120
```

`timeout_seconds` takes any positive number. `output_bytes`, also
optional, sets how much of one shell command's output an answer shows, from
1 byte to 1 MiB; without it an answer shows 16 KiB.

From `examples/tasks`, register the Actor and locate the host file.

```sh
manager -p support compose apply
manager -p support connection path
```

Create the [private file](../examples/tasks/connections.example.yaml) with
mode `0600` as its owner, or add this account to its `accounts` map and
this entry to its `connections` map. An account holds its `provider`,
the `driver`, `executable` and `config_dir` once. A connection lists the
accounts it may use in `accounts`, in your order, or uses the file's
`default_accounts`. Several connections may share an account. Use a dedicated private
directory for each account. Before anything starts, Manager refuses with
`connection_unsafe` a connection whose volume, development copy, toolchain,
read folder or terminal checkout is, holds or lies inside any account's
`config_dir` or the Manager home.

```yaml
version: 3
accounts:
  main:
    provider: anthropic
    driver: docker-agent
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/anthropic-profile
connections:
  company-chat:
    actor: chat
    identity: assistant
    role: chat
    accounts: [main]
```

Manager sets `DOCKER_AGENT_DATA_DIR` to `config_dir`. To supply a provider
key, put it in `agent.env` inside that directory, for example as an
`ANTHROPIC_API_KEY` assignment. Use an owner-only regular file with mode
`0600`. An account serves only its own provider's models, even when
`agent.env` holds another provider's key. Manager passes its path to Docker Agent with `--env-from-file`.
Keep the directory outside source control. Docker Agent can also use its
own credential sources, including mounted secrets. Use a host where those
sources are authorized for the Actor.

Manager gives each Docker Agent instance a temporary home. A resident
Agent keeps that home between tasks and uses a separate working directory
for each restricted session. A task that runs Docker Agent on its own
runs it in a process group of its own, as the Claude CLI runs: at a stop,
a timeout, Ctrl-C in a session and every other end of the run, Manager
sends SIGTERM to that whole group, waits up to 3 seconds, then sends
SIGKILL to what is left, so nothing the engine started outlives its run. The caller's API keys and CLI logins stay
out of the environment. The private profile can optionally allow
[model selection per turn](#choose-a-model-per-turn).
`manager -p support connection check chat` checks the private binding and
runs `docker-agent doctor --json` in the environment a task gets, with
`--env-from-file` when `agent.env` exists, on a team file that names only
a model of the account's provider. Readiness for Docker Agent runs this doctor at
admission too, before each task starts. The doctor sends no prompt and
also looks for a local Docker Model Runner, which Manager ignores. Manager
reads only the doctor's answer about that team file and whether each
credential that model needs was found: a missing one reads
`login_required`. An answer Manager cannot read or that does not show the
team file was loaded, or no answer within 30 seconds, never reads ready.
The doctor sees whether a key is there, not whether the provider accepts
it, so a revoked key still reads ready and the task fails. When the
doctor lists no credential for the model, only `dmr` and `ollama`, which
need none, read ready. Any other provider, such as `amazon-bedrock`,
whose AWS keys the doctor does not list, or one it does not know, reads
`engine_unavailable`. A `chatgpt` account is checked without the
doctor, as the next section says.

### ChatGPT sign-in for Docker Agent

An account of provider `chatgpt` serves `chatgpt/…` models on a ChatGPT
sign-in, not a key. The only way to sign a Docker Agent account in is:

```sh
manager -p support connection login ACCOUNT
```

ACCOUNT is a `docker-agent` account of provider `chatgpt` in the
project's private file; any other answers
`connection_invalid`, and a name the file does not define answers
`account_unknown`. The command makes the folder `chatgpt` inside the
account's `config_dir` with mode `0700` when it is missing, runs Docker
Agent's own `setup` on your terminal with `DOCKER_AGENT_CONFIG_DIR` set to
that folder, in a temporary home, then cleans the folder as before a run
and prints `ready` when the sign-in is there. A setup that ends without one
answers `login_required`; a setup that exits non-zero answers
`login_failed`, and an earlier sign-in file stays. Sign in again the same
way when a task fails because the provider no longer accepts the sign-in.

Of your environment the setup gets only `TERM`, `LANG` and the `LC_…`
variables, so that it can draw on your terminal and open your browser.
Everything else it gets is what every Docker Agent start gets:
`PATH=/usr/bin:/bin`, the temporary home as `HOME` and `TMPDIR`,
`DOCKER_AGENT_DATA_DIR` set to the account's `config_dir`, and automatic
installs and telemetry turned off.

Only an engine on a `chatgpt` account gets
`DOCKER_AGENT_CONFIG_DIR`, set to that folder: a task on such an account,
and an online Agent on one. Every other engine
runs as before, and `DOCKER_AGENT_DATA_DIR` and `agent.env` stay where
they are. Docker Agent also loads settings, aliases, hooks and an `.env`
file from its config folder, so Manager keeps the folder to the engine's
own files, `chatgpt-auth.json`, `.cagent_first_run` and `user-uuid`. Put
nothing else there. Before each engine start on the account:

- with no engine live on the folder, Manager removes every other entry,
  by name inside the folder, never through a link and never outside it,
  and refuses the start with `login_folder_unclean` if anything else is
  still there;
- with an engine live on it, Manager removes nothing, allows only the
  temporary copy that engine writes while it saves a refreshed sign-in,
  and refuses the start with `login_folder_unclean` for anything else.

Only the exact names stay: `Config.yaml` or `HOOKS.D` goes like any other
entry.

Each engine holds a shared lock on the folder for as long as it or a
child of it runs, and Manager reads the folder as idle when it can take an
exclusive lock at once. Manager's own tool server inherits the lock from
the engine but passes it to none of the shell, development, terminal or
container commands it starts, so neither such a command nor a process it
leaves running keeps the folder live. A process that the setup leaves
running does keep it live: `connection login` then answers
`login_folder_unclean` and removes nothing until that process ends.

The folder must be a real directory you own, reached without a link, that
group and others cannot write; the login folder must be reached without a
link too. Otherwise a check, a start or the sign-in answers
`connection_unsafe`. Manager assumes that only you can write in the login
folder, since Docker Agent opens by name the folder that Manager checked
and locked.

Readiness for a `chatgpt` account never runs Docker Agent: its
credential lookup can refresh the sign-in, and a check cut off at 10
seconds could lose the new one. Manager reads only
`chatgpt/chatgpt-auth.json`: ready when it is a regular file you own with
one link and mode `0600`, `login_required` otherwise. Ready means the
file is there, not that the provider accepts it, as for an API key. A
provider is written in lowercase, as Docker Agent matches it:
`provider: ChatGPT` makes the connection `connection_invalid`.

Not verified: whether the provider cancels a sign-in when two engines on
one account refresh it at the same moment, such as two Actors or an online
Agent and a task. Docker Agent locks its refresh only inside one process,
and a refresh that fails reads the file again.

### Claude subscription through the Claude CLI

Docker Agent's Anthropic provider takes only an API key. To use a Claude
subscription login instead, keep the Agentfile as it is (`driver:
docker-agent` with an `anthropic/…` model) and set `driver: claude` on
its private account. Only the host file can make this switch. An
Agentfile with `driver: claude` is still rejected.

```yaml
version: 3
accounts:
  claude-login:
    provider: anthropic
    driver: claude
    executable: /absolute/path/to/claude
    config_dir: /absolute/path/to/claude-profile
connections:
  company-chat:
    actor: chat
    identity: assistant
    role: chat
    accounts: [claude-login]
```

Sign the official `claude` CLI in once with `CLAUDE_CONFIG_DIR` set to
that `config_dir`, and use the directory for nothing else. It must
be a real directory you own that group and others cannot write, reached
without a symlink; otherwise the task fails with `connection_unsafe`. Manager
always sets `CLAUDE_CONFIG_DIR` to it and passes only `PATH` (the
executable's folder, `/usr/bin` and `/bin`), your account's `HOME` and
`USER` (the CLI finds its macOS keychain login by `USER`), a temporary
`TMPDIR`, two switches that turn off tool search and self-update, and
the CLI's MCP timeouts: `MCP_TOOL_TIMEOUT=2147483647` (milliseconds, the
longest a Node timer waits) so the CLI never cuts a long Manager command
first, and `MCP_TIMEOUT=60000` for the tool server's start. An Actor
that starts on its notes, and only such an Actor, also gets
`DISABLE_AUTO_COMPACT=1`, except in a text session's
[conversation](#interactive-sessions), which instead gets
`CLAUDE_CODE_PROJECT_DIR_NAME` to name its project folder. No API key or
other `CLAUDE_CODE_*` variable is passed. Each task
runs one CLI process, in its own process group, in an empty temporary
folder (one for all turns of a conversation) with `--model` set to the name after `anthropic/`, `--restricted`,
built-in tools off and denied by name, no user, project or local settings,
no slash commands, no Chrome, no permission prompts, no stored session
outside a text session's conversation and no MCP server except Manager's, which offers only the tools granted to
that Process. Manager sets no turn limit: a task without tools has no
tool to call, so it ends with its first answer, and with a `schema` the
CLI's own StructuredOutput retries end it, as
`error_max_structured_output_retries`, which fails with `invalid_result`.
As with Docker Agent, the Actor's timeout and a stop bound every run. The CLI's first event must name this session, every granted
tool and no other (with a `schema`, also the CLI's own `StructuredOutput`), only Manager's MCP server (connected when tools are
granted), the `dontAsk` permission mode, the requested model, only
built-in plugins, no skills or slash commands and the default output
style. Do not add `--safe-mode`: it drops Manager's MCP server. Manager fails the task, and stops the CLI with every
child it started, if that check fails, a hook runs (managed settings can
still load hooks), the CLI reports any other tool, a result without a
call, another session or an event type Manager does not know, one line
of its output passes 2 MiB, or no final result arrives. The CLI's
heartbeat every 30 seconds of a long tool call passes when it names an
open call and that call's tool, and `auth_status` and
`tool_use_summary` events are ignored. The run's total output is bounded only by its
deadline, as the CLI's stream repeats each tool result. To stop the CLI,
for a stop, a timeout, Ctrl-C in a session or a failure, and once it has
exited, Manager sends SIGTERM to its process
group, waits up to 3 seconds while Manager's tool server ends any running
command and releases its workspace, then sends SIGKILL to what is left.

Such an account declares `provider: anthropic`, so it serves only
`anthropic/…` models, and a request selects one with `model`, such as
`anthropic/claude-opus-4-1`, as with Docker Agent. A connection on this account may hold a
`shell`, terminals and development checkouts as a Docker Agent connection
does. The CLI sees them only as the Manager tool `mcp__manager__shell` in
`--allowedTools`. Manager's tool server runs the container or the macOS
development sandbox from your connection and approvals, as for Docker
Agent. Neither gets `config_dir` or this host file, which no grant may
overlap, nor the CLI's `HOME` unless you grant a folder in it, and a
command gets no open file beyond its standard input, output and error. The
saved workspace belongs to the Actor: the same Actor on a Docker Agent
account and on a claude account resumes the same `/work` save and
development copies. Each run is bound to the account's executable file as
it was at the start, so point the account's `executable` at a pinned copy
of the CLI that does not update itself: an update during a run fails that
run's next Manager tool call and closes an open terminal. An Actor on a
`claude` account, or whose connection lists several accounts, cannot
stay online with `manager up`.
A request's `schema` reaches the CLI as `--json-schema`, and the
instruction asks the model to answer by calling `StructuredOutput`. The
result is that call's object from the CLI's `structured_output`, never
the model's text, once Manager has checked it against the schema itself.
That call is not a Manager tool call: it is not counted or streamed. A
missing or mismatching object, or the CLI's
`error_max_structured_output_retries`, fails with `invalid_result`. Its
[cause](#failure-causes) is `absent` when the CLI gave no object.
Sessions and live usage work as with Docker Agent; the context
limit stays unknown. A run that ends before the CLI's final total, such
as a stopped one, keeps its counts marked partial: reports and budgets
treat its tokens and cost as unknown. `connection check` runs only `claude auth status`, reads its signed-in
flag and reports `login_required` for a signed-out folder, with no model
call. A task whose account is signed out is refused before its Process
with `model_unavailable`, cause `signed_out`, naming the account; a run
the CLI finds signed out after it starts fails with `login_required`.
`manager inspect` shows the engine without private paths. This engine
is temporary and goes once Docker Agent offers a restricted Claude
harness.

### Upgrade to a version 3 connections.yaml

Manager reads only `version: 3`. It refuses a version 1 or 2 file with
`connection_requires_version_3` and converts nothing: rewrite the file by
hand, then run `manager connection check ACTOR` for each Actor. Manager
reads the whole file for every task, so a file over 1 MiB, room for
thousands of connections, is refused with `connection_too_large`.

In version 3 an account is one provider with one login and declares that
`provider`, and a connection lists accounts, not models. Here is one
connection before and after. Its one Docker Agent profile held both an
Anthropic and an OpenAI key, so it becomes two accounts that share the
folder.

```yaml
# Before: version 2
version: 2
accounts:
  main:
    driver: docker-agent
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/profile
connections:
  company-chat:
    actor: chat
    identity: assistant
    role: chat
    providers:
      - {name: claude, account: main, model: anthropic/claude-sonnet-4-5}
      - {name: codex, account: main, model: openai/gpt-5}
```

```yaml
# After: version 3
version: 3
accounts:
  main:
    provider: anthropic
    driver: docker-agent
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/profile
  openai:
    provider: openai
    driver: docker-agent
    executable: /absolute/path/to/docker-agent
    config_dir: /absolute/path/to/profile
connections:
  company-chat:
    actor: chat
    identity: assistant
    role: chat
    accounts: [main, openai]
```

| Version 2 | Version 3 |
| --- | --- |
| An entry under `accounts` | The same entry with its `provider`. An account that served two providers becomes two accounts, which may share `config_dir` |
| `providers: [{name, account, model}]` on a connection | `accounts: [NAME, …]` in your order, or the file's `default_accounts` for every connection that lists none. Provider names and models go |
| The first provider's model, the default | The Agentfile's `model`, served by the first listed account of its provider |
| `"engine": NAME` in a request | `"model": "provider/model"`, and `"account": NAME` to choose among accounts of one provider |
| `manager stats --by provider` | `manager stats --by account` |
| `socket` and `answer_reader` for CortexOS | Unchanged, with no `accounts` |
| `actor`, `identity`, `role`, `networks`, `mcp`, `shell`, `terminals`, `development`, `volumes` | Unchanged |

A version 1 file goes the same way: each connection's `driver`,
`executable` and `config_dir` become an account with its `provider`, and
its `model` and `engines` go.

**The model list is gone.** In versions 1 and 2 the connection named every
model a request could choose, and on a pay-per-token account that list was
the operator's spend control. Version 3 has no model list: a request may
choose any model of an approved account's provider, a more expensive one
too. Approve a pay-per-token account only where any of its models may run,
and cap spend with [task limits](#task-limits).

An account the connection lists but the file does not define fails with
`account_unknown`. A rewrite that keeps the same values keeps:

- each saved workspace, including `MEMORY.md`, and each development copy;
- usage history and Process records. Runs that recorded no account show
  `(unknown)` under `stats --by account`.

The rewrite does not keep:

- queued inbox and board messages: the queue's name changes once, and the
  Actor starts a new, empty queue. From version 3 on the name holds no
  account or model, so editing the accounts keeps the queue;
- remembered approvals of any scope, file decisions for volumes and
  approved extra checkouts: approve them again. They are now kept for each
  account and model, so adding or removing another account keeps them;
- an online Agent: restart it;
- detached conversations and live terminals: start new ones.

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
See the [one-page architecture overview](../architecture.html) for a shorter view.

The [architecture picture in the README](../README.md#architecture) shows Manager's parts on one machine and what it calls outside itself.

The [executable](../cmd/manager/) dispatches commands to the [CLI](../internal/cli/).
It [selects a project](../internal/project/) and calls two public Go packages.
Applications decide who gets a task.

| Package | Responsibility |
| --- | --- |
| [`agent`](../agent/) | `agent.Load` reads a Compose file, resolves the Agentfiles and validates the whole team. `Team.AccessFor` calculates the permissions each Actor can use. |
| [`runtime`](../runtime/) | `Read` takes a read-only snapshot. `Registry.Plan` and `Host.Apply` share validation and registration rules. `Host.Up` also starts the selected Actors. The host owns worker lifecycle and recovery. |

The [engine adapter](../internal/driver/docker.go) generates a private team
with one native model and only the authorized Manager toolset. One-shot
runs use `--safety restricted` and stdin. The [resident worker](../runtime/resident.go)
starts `docker-agent serve api` on a private Unix socket, creates a restricted
session for each Process and deletes it when the caller finishes or disconnects.
Both modes keep sessions in memory. Manager validates the event stream and any
requested JSON schema before returning the final result.

The [internal services package](../internal/services/) owns the local tool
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
This implementation targets one host. The [roadmap](PLAN.md) covers
executable distribution, application integration, a second backend
and capacity measurements.

## Running a task from an application

The application chooses the task, the Actor and the instance. Manager
looks up that Actor, runs one Process and returns a checked result to the caller.

```mermaid
C4Container
    System_Ext(app, "Application", "Prepares the task and decides what to do with the result")
    System_Boundary(manager, "Manager") {
        Container(cli, "Local CLI", "Go", "Resolves the Actor and records the run")
        ContainerDb(registry, "Project registry", "Local JSON", "Definitions and run metadata")
        ContainerDb(profiles, "Host connections", "Private YAML", "Approved profile and executable paths")
    }
    System_Ext(driver, "Docker Agent", "Runs one native model task with the approved tools")
    Rel(app, cli, "Runs, inspects or stops a task", "JSON or MCP over stdio")
    Rel(cli, registry, "Reads grants and records status")
    Rel(cli, profiles, "Matches the Actor and connection")
    Rel(cli, driver, "Opens a restricted session and collects its answer")
    Rel(cli, app, "Reports lifecycle events and returns the result to the caller", "JSON or MCP over stdio")
```

`manager up` starts selected echo workers and Docker Agent Actors. Use
`manager compose apply` to register Actors without starting workers.
Leave the CortexOS review driver and external MCP clients out of `start`.
Use `run` for individual requests and `session` for conversations with Docker Agent.

To try the interface offline from `examples/team`, use a fresh project.

```sh
manager -p demo compose apply compose.yaml
echo '{"version":1,"request_id":"review-1","input":{"text":"hello"}}' |
  manager -p demo run bob-review --json
manager -p demo history bob-review
```

For a real model request, complete the [login setup](#logins-and-secrets).
From `examples/tasks`, `manager -p support run chat --json < request.json`
submits the [sample request](../examples/tasks/request.json) to the provider.
This can incur usage charges. Applications should pipe requests directly.

- **Input** is one JSON object up to 1 MiB. Use `version: 1`, a unique
  non-sensitive `request_id` and an `input` object. Echo returns that object.
  Model Actors accept `prompt`, optional `system` and an optional inline
  JSON `schema`. Manager validates the result locally when given a schema.
  Applications can include a top-level
  [`workspace_id`](#separate-instances-of-the-same-actor) to isolate saved files
  and [`model` and `account`](#choose-a-model-per-turn) to select a model
  and an approved account.
- **Output** contains `request_id`, `process_id`, `status` and either `result`
  or a safe `error` code, with its [cause](#failure-causes) when the code has
  several. Model runs also include `backend_id`. Accept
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

Manager approves only what a run may touch. Applications own masking,
conversation memory, approval of what a result causes and any actions
derived from the result. The [integration plan](PLAN.md#application-integration)
covers the review adapter and what remains to verify with real accounts.

### Failure causes

A failed run keeps its error code. When that code has more than one
cause, the result also holds `cause`: a fixed `reason` word and, where it
helps, the `path` in the request's schema, the Manager `tool` or the
`account`. For
example:

```json
{"request_id":"review-7","process_id":"p-1","status":"failed","error":"invalid_result","cause":{"reason":"missing","path":"/verdict"}}
{"request_id":"review-8","process_id":"p-2","status":"failed","error":"invalid_response","cause":{"reason":"cut_off"}}
{"request_id":"review-9","process_id":"p-3","status":"failed","error":"tool_failed","cause":{"reason":"unavailable","tool":"manager.send"}}
```

Process inspect and history, the `result` event, `stats --details --json`
and the [run record](#read-the-record-of-earlier-runs) carry the same
object. Text output adds `cause=`, `path=`, `tool=` and `account=` after
the error. A
cause never quotes or derives from the model's text, a tool's output, a
prompt or a credential.

| Error | `reason` |
| --- | --- |
| `invalid_result` | `not_json`: the answer is not JSON. `type`, `missing`, `unexpected` (a property the schema forbids) or `value`: the answer breaks the schema at `path`. `absent`: the Claude CLI gave no object. |
| `invalid_response` | `empty`: no output. `unreadable`: a line that is not an event. `unknown_event`: an event type Manager does not know. `out_of_order`: an event where none can come. `other_session`: an event of another session. `cut_off`: the reply ended before its end. `unfinished`: the engine stopped early or with a call open. `no_answer`: a blank answer. |
| `tool_failed` | `invalid_arguments`: the arguments did not fit the tool. `interrupted`: the call ended with its task. `unavailable`: the teammate, inbox, board or grant it needs is gone or changed. `failed`: any other error. `unreported`: the engine reported a failure Manager's tool server did not, such as a call the engine refused itself. `tool` names the tool. The word is the server's for that very call, which it knows by the Claude CLI's call id or by a Docker Agent call's tool and arguments. |
| `unexpected_tool` | `not_granted`: a tool the run was not granted. `wrong_toolset`: the engine loaded another set of tools. |
| `driver_failed` | `exit`: the engine exited with an error and no event of its own about it. `engine_error`: the engine reported an error in its stream. `no_result`: the engine exited with an error part way through its stream. `too_large`: a Docker Agent one-shot reply past 2 MiB, which keeps this code where other replies answer `response_too_large`. `disconnected`: the stream broke. `setup`: Manager could not prepare the call. `conversation_lost`: the Claude CLI could not resume a text session's conversation, or reported another session in it. `conversation_too_long`: the conversation is too long for the model. |
| `response_too_large` | `too_large`. |
| `init_missing` | `empty`: no output. `out_of_order`: the first event was not the start. |

`path` is a JSON Pointer built only from names the schema declares. `*`
stands for any array item or any property the schema does not name, and
a forbidden property points at its object, so a name only the answer holds
never appears. A path over 512 bytes is left out and the reason stays.

A refused task carries a cause too, so the application or the operator
knows which rule to fix. Its `reason` is one fixed word per rule, never a
path, a model name, or a value from the connection file or the request.
Only `account` names the account a check or refusal is about, a name
`manager inspect` shows too:

```json
{"request_id":"review-10","status":"refused","error":"handoff_unavailable","cause":{"reason":"stale"}}
```

| Error | `reason` |
| --- | --- |
| `connection_invalid` | `format`: the file is not a version 3 connection file. `provider`: an account's provider breaks its rules, such as a `claude` account not on `anthropic`. `terminal`, `development`, `shell`, `volume`, `account` or `socket`: that part of the connection breaks its rules. |
| `connection_denied` | `unmatched`: no connection for this Actor, identity and role. `engine`, `model`, `network` or `tool`: the connection does not grant that part of the Actor; `model` means no listed account serves the provider of the Actor's own model. |
| `model_unavailable` | `no_account`: no approved account serves the requested model's provider, or the named account does not. `signed_out`: the account that serves it has no login or key, and `account` names it. |
| `connection_unsafe` | `file`, `env_file`, `login_folder` or `signin_folder`: that file or folder is not private to this user. `granted_path` or `read_folder`: a granted path reaches a private one. |
| `invalid_schema` | `not_object`: not a JSON object. `too_large`: over 64 KiB. `not_inline`: a `$ref` or `$dynamicRef`, which Manager never resolves. `keyword`: a keyword the schema library refuses. |
| `invalid_input` | `fields`: unknown or mistyped input fields. `prompt`: a blank prompt. `unsupported`: a field this Actor's engine cannot take. |
| `engine_unavailable` | `check_failed`: the engine's check failed. `no_credential`: the engine found no credential for the model. `not_started`: `manager connection login` could not start the engine's sign-in setup. |
| `handoff_unavailable` | `request`: the request's change fields do not fit together, or a session turn asked for a review. `unsupported`: this instance cannot hand changes over. `unknown_change`: no reviewable change matches. `stale`: the change moved since it was named. `copy_failed`: taking or staging the copy failed. `changed`: the Process or its copy changed during the handoff. `interrupted`: the run ended before the change was taken. |

Some refusals must not tell whether something exists, so they share one
word. `unmatched` covers a missing connection and one for another Actor,
identity or role. `unknown_change` covers an unknown Process or change,
another project's, instance's or checkout's change, a failed run and a run
a later turn replaced. `no_account` covers an account the connection does
not list, one of another provider, one it no longer approves and a model
asked of an Actor that runs no model. `connection_unavailable` and
`connection_requires_version_3` have one cause each and carry none.

#### What the engine said

When an engine run fails, Manager keeps what the engine itself said about
it: the end of its stderr and the message of its error event, at most
16 KiB of each, since only the end explains an error. Manager holds only
that end in memory while the engine writes, so an engine that logs until
its deadline fills neither memory nor disk. These words may quote a
provider's reply or name the account, so they stay in a file of mode 0600,
`ID.engine`, in the project's own folder inside the Manager home, and no
result, event, history or record holds them. `manager trace ID` names the
file after the failed Process's error, as `engine_output=PATH`. A project
keeps at most 1 MiB of these files and its gates' output files,
`ID.gate`, together, about the last 30 engine failures: writing a new one
of either removes the oldest of both, never the new one itself, since they
take the host's disk and only recent runs are worth diagnosing. So a gate
that wrote more than 1 MiB leaves only its own file. A resident Docker Agent server
writes one stderr for all its turns, so its file holds the end of that
stderr at the time of the failure.

### Local application API

A trusted application such as CortexOS can launch Manager once for a
registered Docker Agent Actor. The application owns the conversation,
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

The [client test](../tests/api_test.go) uses the Go MCP SDK. After the MCP
handshake, call the following tools with JSON arguments.

| Tool | Example arguments | Result |
| --- | --- | --- |
| `run` | `{"version":1,"request_id":"review-1","input":{"prompt":"Review this draft."}}` | One ordinary task response. The same optional `project`, `workspace_id`, [`model` and `account`](#choose-a-model-per-turn), [board scope](#workspace-board), system instructions and schema rules apply. |
| `inspect` | `{"request_id":"review-1"}` | Actor, Process and instance IDs, selected model and account, status, whether it can be stopped and recorded events. Prompts and answers stay private. |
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
to 64 updates and 8 KiB of encoded messages total, which bounds the
batch a prompt receives. One message may take all of it. A message
larger than that returns `message_too_large`, since no wait makes room
for it. Any other overflow returns `inbox_full`. Manager remembers hashes for the last 128 accepted
IDs. A watch can wait any time from the oldest matching message. `manager trace` reports inbox bytes added to a prompt.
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

### Follow a run as AG-UI events

An application can show a person what an agent is doing while its run
still works: which command it runs, when it started, how it ended.
`--ag-ui` writes one request's run as events of the
[AG-UI protocol](https://docs.ag-ui.com) (Agent-User Interaction
Protocol, 1.0), so any AG-UI client can read it.

```sh
manager -p cortexos-codex events --request-id review-1 --ag-ui
manager -p cortexos-codex events --request-id review-1 --ag-ui --commands
```

Standard output holds one JSON object per line, one event each, and
nothing else. Start the follower shortly before or after submitting: it
waits for the request ID to appear, with no bound, and replays the run
from its start, so either way it writes the same lines. It ends after
the run's end event, or when you interrupt it, and exits 0 either way;
the task goes on. Without `-p` it looks across the Manager home and
refuses a request ID two Processes share before it writes anything.
Once it has written `RUN_STARTED` it follows that one Process to its end,
whatever appears later, and only your interrupt ends it without
`RUN_FINISHED` or `RUN_ERROR` as its last line. It reads only Process history
and the run's record under the project home. It starts nothing, changes
nothing and uses no model. It reads the record every quarter second, as
a text session does.

| Manager | AG-UI event |
| --- | --- |
| The Process starts | `RUN_STARTED`: `runId` is the request ID, `threadId` the instance ID, else the Process ID; `metadata` holds `process`, `actor` and `project`, the Manager project. |
| A shell command starts | `TOOL_CALL_START` with `toolCallName` `manager.shell` and a `toolCallId` unique in the run, then `TOOL_CALL_ARGS` only with `--commands`, then `TOOL_CALL_END`. |
| A shell command ends | `TOOL_CALL_RESULT` with `role` `tool`, `messageId` the call's ID with `-result`, and `content` the JSON text `{"exit": N or null, "duration_ms": N, "output_bytes": N}`. |
| A send starts | The same three events with `toolCallName` `manager.send`; with `--commands` the arguments are `{"actor": NAME, "thread": NAME}`. |
| A send ends | `TOOL_CALL_RESULT` with `content` `{"status": WORD, "duration_ms": N, "process": ID}`, the teammate's Process when it ran as one. |
| The run succeeds | `RUN_FINISHED` with `outcome` `{"type":"success"}` and `metadata` `{"status":"succeeded"}`. |
| The run is stopped | `RUN_FINISHED` with `outcome` `{"type":"cancelled"}`. |
| The run fails or exits | `RUN_ERROR` with `message` Manager's error word, `code` its cause when there is one, and `metadata` `{"status": WORD}`. Nothing follows it. |
| History can no longer be read or no longer shows the Process | `RUN_ERROR` with `message` `history_unreadable`; the command says why and exits 1. |

`timestamp` is milliseconds since 1970: the time Manager wrote the
record entry, to the millisecond, or the Process's start and end in its
history. In AG-UI `TOOL_CALL_END` ends a call's arguments, not the call:
a command still running is one whose `TOOL_CALL_RESULT` has not come.
`exit` is null for a command stopped at its deadline or a call that
failed before it ran. `output_bytes` is the size of the answer the agent
saw after its exit line, which may be shortened, and a command cut off by
the record's bound or by the run's end gets no `TOOL_CALL_RESULT`. With
`--commands`, `TOOL_CALL_ARGS` holds a command as at most 400 bytes of
valid UTF-8, each run of invalid bytes one U+FFFD, cut at a character
boundary, with `metadata` `{"truncated": true}` when it was cut: 400
bytes is a line or two for a person following along, and the command
stays in the private run record, which has its own bound.

Only a run that keeps a [run record](#read-the-record-of-earlier-runs) shows its commands
and sends: one on a development copy or a host shell. Any other run,
an Actor without a shell among them, still gets `RUN_STARTED` and its
end. The stream holds no output text, prompt or answer. It does not show
a teammate's own commands: follow the teammate's Process apart. It does
not show other tools (list, board, inbox, request, read), since Manager
stores no time for each of their calls. A send appears as it starts in
records written since this release; in an older record it appears as it
ends, its start dated by its measured duration.

With `--commands` the stream shows text an agent wrote, and a command
line can hold a secret or a whole file body. Show it only to whoever may
read the run record, and only as plain text, never as markup.

## Docker

The [Dockerfile](../packaging/docker/Dockerfile) packages Manager and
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

Developers need Go 1.25 or newer. The first build downloads public
dependencies. From the repository root, build a development binary or
package the CLI for installation.

```sh
go build -o bin/manager ./cmd/manager
make package
```

`make package` writes a `.tar.gz` archive and its SHA-256 checksum to
`bin/dist/`. It defaults to the host platform and version `dev`. Set
`VERSION`, `GOOS` and `GOARCH` to build a specific release target.
The [packaging script](../packaging/release/package.sh) bundles the example
team, [installation instructions](../packaging/release/INSTALL.md), license
and third-party notices.

Run `make test` for `go vet` and the Go race suite. The [walkthrough](../tests/lifecycle_test.go)
and [project tests](../tests/project_test.go) build the real CLI and launch
workers with private Unix sockets in temporary registries. In a
development copy the tests use its private `TMPDIR`, keep each socket
path short, and skip only the test or subtest that needs a nested
sandbox, a pseudo terminal, the controlling terminal by `/dev/tty` or the
system account's name, naming the refusal; any other error fails. Set
`MANAGER_TEST_AGENT` to an absolute Docker Agent binary path to include
the [loopback MCP test](../tests/engine_test.go). It uses test credentials.
The optional shell checks use `MANAGER_TEST_DOCKER` (an absolute CLI path),
`MANAGER_TEST_SOCKET` (a local Unix socket) and `MANAGER_TEST_IMAGE` (a
cached Linux image ID starting with `sha256:` and containing `/bin/sh`).
Set `MANAGER_TEST_BIND` to an existing Docker-shared temporary directory
to exercise terminal and mount approvals with disposable Git checkouts.
On macOS, set `MANAGER_TEST_SOURCE` to a trusted local repository,
`MANAGER_TEST_BRANCH` to its branch and `MANAGER_TEST_SCRIPT` to a check
to run in a disposable development copy.

The [Edda specification](../knowledge/spec/system.md) links [CLI operations](../knowledge/spec/modules/cli/Manager.md)
and [requirements](../knowledge/spec/sections/R3/) to the Go tests. Building, running
and testing Manager with Go alone requires no Edda installation.

With an Edda checkout beside this repository and Node.js 22.22, read
what is agreed before you change it. These reads write nothing. Run
them in the checkout whose spec you mean:

```sh
node ../edda/bin/edda.mjs find "which checks does a review run"
node ../edda/bin/edda.mjs context internal/shell/candidate.go
node ../edda/bin/edda.mjs spec read S1.21.2
node ../edda/bin/edda.mjs spec read reviews --text
node ../edda/bin/edda.mjs spec diff <from> <to> --text
```

`find` locates the agreed line by its wording. `context` takes a file,
an ID or a task and shows the intent, the goal, the requirement, what
awaits the operator and the tests. `spec read reviews` lists every line
that awaits the operator, and `spec diff` lists the agreements that
changed between two commits, which is the change list for an application.

Work from the intent to a measurable goal, the smallest action and its
evidence. Correct a misleading line where it lives, and add no record
only to satisfy Edda. A line that awaits the operator is not approval,
and a brief is not the operator's word.

The gate is `make verify EDDA_DIR=/path/to/edda`. It runs the files in
`EDDA_DIR`, so point it at a clean checkout of the revision pinned in
the [Makefile](../Makefile), never at a checkout under development. It
writes `bin/requirements.json`. The [acceptance examples](../knowledge/spec/ac/) link
the operation contracts and observable CLI behavior to Go tests. Edda's
separate model runner and benchmark have no adapter yet.

The registry, runtime, CLI, Compose format, documentation and examples
are open source under [Apache 2.0](../LICENSE). See the
[third-party notices](../packaging/THIRD_PARTY_NOTICES) for dependencies.
