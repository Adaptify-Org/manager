# Manager

**Docker made applications deployable. Manager makes agents deployable.**

Manager is an open-source **registry and runtime for agents**. Describe an agent
once in an [Agentfile](examples/team/Agentfile), assemble a team in
[compose.yaml](examples/team/compose.yaml), and run `manager up`.
No orchestration code required.

The **registry** pairs an Identity with a Role to create an **Actor**, such as
Alice working as a reviewer. The **runtime** starts a **Process** for each
Actor you choose to run. Stop the whole team with `manager down` and every
Actor stays registered.

## What Manager supports

| Capability | Available today | Our vision |
| --- | --- | --- |
| Agent definitions | Reuse Agentfiles, Role instructions and skills across a team. | Choose a model and provider for each Actor. |
| Deployment | Preview changes, start selected Actors and restart individual Processes on one host. | Deploy teams across hosts and scale them independently. |
| Tools and access | Use permissions and logical networks to control access to the bundled MCP tool. | Deploy MCP servers alongside agents and manage their secrets. |
| Memory and storage | Keep registrations and Process history across restarts. | Mount volumes for files. Store memory locally or in CortexOS and choose which Actors share it. |
| Communication | Send a message to a running worker. | Let Actors message each other and respond to events. |
| Operations | Inspect status, permissions and lifecycle logs by project. | Trace tool calls, track usage and set cost limits. |

**The current prototype runs locally on macOS and Linux.** The bundled echo
worker repeats messages, returns skill instructions and calls a local MCP
tool. You can try it without a model key. Model-backed execution is planned.

[Install](#install) · [Try it](#try-it) · [Commands](#commands) · [Projects](#projects) · [Compose a team](#compose-a-team) · [Architecture](#architecture) · [Applications](#running-a-task-from-an-application) · [Docker](#docker) · [Plan](docs/PLAN.md)

## Install

Manager runs from **one executable**. You can run it without Go, Docker,
or a source checkout.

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
two Roles, and only her developer Process starts by default.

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
| `manager ps` | Show each Actor's Identity, Role, status and Process ID, including idle Actors. Use `--json` for scripts. |
| `manager logs -f [ACTOR]` | Follow starts and endings. Omit `-f` for a single listing. Entries exclude messages, tool arguments and skill contents. |
| `manager inspect ACTOR` | Compare the registered definition and access with the live Process snapshot. |
| `manager start\|stop\|restart ACTOR` | Operate on a registered Actor. A restart uses the last saved definition. |
| `manager down` | Stop all Processes in this project. Keep registrations and history. |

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

## Projects

The directory containing the entry file identifies a project. Two folders
named `team` have separate registries. Files in the same folder share one.
From elsewhere, run `manager -f examples/team/compose.yaml ps` to select
that directory, or use the same explicit name on every command, such as
`manager -p reviews up` and `manager -p reviews down`. A named project
has its own registry and works across directories.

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

The operator can inspect all definitions with `manager list`. These
permissions limit the worker's built-in operations. All local workers
share the operator's OS account. Keep secrets out of the files.

## Architecture

The CLI submits the resolved team to one local host. The host keeps
registrations and running Processes separate.

```mermaid
C4Component
    Person(operator, "Operator")
    Container(cli, "CLI", "Go", "Resolves team files and selects a project")
    Container_Boundary(host, "Local runtime host") {
        Component(api, "Host API", "Go", "Applies definitions and handles lifecycle requests")
        ComponentDb(store, "Project registry", "Local JSON", "Team, revision and Process history")
        Component(supervisor, "Supervisor", "Go", "Reserves starts and checks worker ownership")
    }
    Container(worker, "Process", "Echo worker", "One running Actor with local skills and MCP tools")
    Rel(operator, cli, "Chooses a team or Actor")
    Rel(cli, api, "Applies or runs")
    Rel(api, store, "Validates and saves")
    Rel(api, supervisor, "Requests a start or stop")
    Rel(supervisor, worker, "Starts and contacts", "Private Unix socket")
```

The [executable](cmd/manager/) dispatches commands to the [CLI](internal/cli/).
It [selects a project](internal/project/) and calls two public Go packages.
Applications decide who gets a task.

| Package | Responsibility |
| --- | --- |
| [`agent`](agent/) | `agent.Load` reads a Compose file, resolves the Agentfiles and validates the whole team. `Team.AccessFor` calculates the permissions each Actor can use. |
| [`runtime`](runtime/) | `Read` takes a read-only snapshot. `Registry.Plan` and `Host.Apply` share validation and registration rules. `Host.Up` also starts the selected Actors. The host owns worker lifecycle and recovery. |

The [internal services package](internal/services/) owns the local tool
catalog and MCP transport. The worker checks the Process's permissions
before calling a service.

| Event | Runtime behavior |
| --- | --- |
| Two clients start one Actor | Both receive the same live Process ID. |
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

**Proposed** — the application chooses the task and the Actor. Manager
looks up that Actor, runs one Process and returns the result to the caller.

```mermaid
C4Container
    System_Ext(app, "Application", "Prepares the task and decides what to do with the result")
    System_Boundary(manager, "Manager") {
        Container(cli, "Local CLI", "Go", "Resolves the Actor and records the run")
        ContainerDb(registry, "Project registry", "Local JSON", "Definitions and run metadata")
    }
    System_Ext(driver, "Execution backend", "Runs one task under the approved restrictions")
    Rel(app, cli, "Requests a task for one Actor", "JSON on stdin")
    Rel(cli, registry, "Reads grants and records status")
    Rel(cli, driver, "Starts a fresh run and collects its answer")
    Rel(cli, app, "Returns the Process ID, status and result", "JSON on stdout")
```

Today, `manager up` starts long-lived workers and reuses them on the
next call. The proposed `manager -p reviews run bob-review --json` would
use a registered Actor for one task. Two successive reviews would share
the Actor's Identity and Role. Each would get a new Process ID and a
fresh workspace.

The application owns its workflow, memory and approvals. A project can
define a runner, executor and reviewer as separate Actors. The application
decides when a review follows an execution. A chat application can use
the same interface with a single Actor and no tools.

Only the echo worker is available today. See the [integration plan](docs/PLAN.md#application-integration)
for the proposed request format and the first two adapters.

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
The [packaging script](packaging/release/package.sh) bundles the example
team, [installation instructions](packaging/release/INSTALL.md), license
and third-party notices.

Run `make test` for `go vet` and the Go race suite. The [walkthrough](tests/lifecycle_test.go)
and [project tests](tests/project_test.go) build the real CLI and launch
workers with private Unix sockets in temporary registries.

The [Edda specification](spec/system.md) links [CLI operations](spec/modules/cli/Manager.md)
and [requirements](spec/sections/R3/) to the Go tests. Contributors with
the optional Edda checkout and Node.js 22.22 can run
`make verify EDDA_DIR=/path/to/edda` at the revision pinned in the
[Makefile](Makefile). It writes `bin/requirements.json`. The acceptance
examples are contracts checked through Go tests. Edda's separate model
runner and benchmark have no adapter yet. Building, running and testing
Manager with Go alone requires no Edda installation.

The registry, runtime, CLI, Compose format, documentation and examples
are open source under [Apache 2.0](LICENSE). See the
[third-party notices](packaging/THIRD_PARTY_NOTICES) for dependencies.
