# Manager

**Register agents and run them from declarative files. No orchestration code required.**

Manager’s **registry** remembers who your agents are and which roles they can fill.
The **runtime** starts and stops their processes. Stop every process and
your team is still registered.

Write an [Agentfile](examples/team/Agentfile) once to describe what an agent can do.
Use [Compose](examples/team/compose.yaml) to give it an Identity and a Role, connect
it to services, and choose which agents to start.

From the team directory, run `manager up`. The longer form,
`manager compose up`, does exactly the same thing. Both read
`compose.yaml` in the current directory unless you supply a file.

**Local prototype for macOS and Linux.** The bundled echo worker lets you
test registration, execution and tool access without a model key. It echoes
messages and can call a local MCP tool. It does not reason over instructions
or perform a code review.

[Try it](#try-it) · [Compose a team](#compose-a-team) · [Architecture](#architecture) · [Docker](#docker) · [Plan](docs/PLAN.md)

## Try it

Build with Go 1.25 or newer. The first build downloads public dependencies.
Use a fresh registry for this walkthrough.

```sh
go build -o bin/manager ./cmd/manager
export PATH="$PWD/bin:$PATH"
export MANAGER_HOME="$(mktemp -d /tmp/manager.XXXXXXXX)"
cd examples/team
manager compose check
manager up
manager ps
```

An **Actor** is a registered agent. A **Process** is one execution of that
Actor. The sample registers three Actors and starts two Processes.

| Actor | Identity | Role | After the first start |
| --- | --- | --- | --- |
| `alice-dev` | Alice | Developer | Running |
| `alice-review` | Alice | Reviewer | Registered and idle |
| `bob-review` | Bob | Reviewer | Running |

Run the longer form. The two Process IDs stay the same. Then ask Bob
for his review instructions and call a tool through his worker.

```sh
manager compose up
manager inspect alice-review
manager send alice-dev "hello"
manager skill bob-review review
manager call bob-review text.uppercase "ready for review"
```

The tool returns `READY FOR REVIEW`. Try the same call as `alice-dev`.
The developer lacks the grant and the network connection.

Start Alice as a reviewer too. Restart her developer Process and check
its history. Only the developer Process gets a replacement ID.

```sh
manager up review.compose.yaml
manager stop alice-dev
manager start alice-dev
manager history alice-dev
manager stop alice-dev
manager stop alice-review
manager stop bob-review
cd ../..
```

Workers outlive the CLI. Keep the same `MANAGER_HOME` to manage
them from another shell. New installations default to `~/.manager`.
Use a short path to a private, user-owned directory for the Unix sockets.

For existing installations, `MANAGER_HOME` takes precedence over
`AGENT_RUNTIME_HOME`. With neither variable set, Manager reuses an existing
`~/.agent-runtime` registry if `~/.manager` has none. It leaves the files in place.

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
- **Preview** with `manager compose config review.compose.yaml`.
  Both `config` and `check` work without opening a registry.
- **Register** with `manager compose apply FILE`. Supplied records replace matching
  names, including the complete assignment list for each supplied Identity.
  Omitted records remain registered. Use `manager compose apply --if-revision 1 FILE`
  to reject an edit if the current revision has changed.
- **Run** with `manager up FILE`. This also registers the team. The start
  list adds running Processes. Removing an Actor from it leaves a running
  Process alone. Use `manager stop ACTOR` explicitly.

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
    Container(cli, "CLI", "Go", "Reads Agentfile and Compose files")
    Container_Boundary(host, "Local runtime host") {
        Component(api, "Host API", "Go", "Applies definitions and handles lifecycle requests")
        ComponentDb(store, "Registry", "Local JSON", "Team, revision and Process history")
        Component(supervisor, "Supervisor", "Go", "Reserves starts and checks worker ownership")
    }
    Container(worker, "Process", "Echo worker", "One running Actor with local skills and MCP tools")
    Rel(operator, cli, "Chooses a team or Actor")
    Rel(cli, api, "Applies or runs")
    Rel(api, store, "Validates and saves")
    Rel(api, supervisor, "Requests a start or stop")
    Rel(supervisor, worker, "Starts and contacts", "Private Unix socket")
```

The [CLI](cmd/manager/) calls two public Go packages. Applications decide
who gets a task.

| Package | Responsibility |
| --- | --- |
| [`agent`](agent/) | `agent.Load` reads a Compose file, resolves the Agentfiles and validates the whole team. `Team.AccessFor` calculates the permissions each Actor can use. |
| [`runtime`](runtime/) | `Host.Apply` registers a team. `Host.Up` also starts the selected Actors. The host owns the registry, worker lifecycle and recovery. |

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
This implementation targets one host. The next step is a CortexOS adapter
that reuses its supervisor and per-run accounts. Multi-host scheduling and
capacity measurements are on the [roadmap](docs/PLAN.md).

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

Run `go test -race ./...` and `go vet ./...`. The [walkthrough test](tests/lifecycle_test.go)
builds the real CLI and launches workers with private Unix sockets.

The registry, runtime, CLI, Compose format, documentation and examples
are open source under [Apache 2.0](LICENSE). See the
[third-party notices](packaging/THIRD_PARTY_NOTICES) for dependencies.
