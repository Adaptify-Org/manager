# Manager

**Docker made applications deployable. Manager makes agents deployable.**

Manager is a registry and runtime for AI agents. You describe each agent in an `Agentfile` and the team in `compose.yaml`. Manager registers each agent as an **Actor**, runs every task as its own **Process** with only the tools you granted, and records what it did and what it spent.

**Status:** a preview that runs on one machine, macOS or Linux. It does not deploy across machines yet.

- **Declare a team; don't script it.** One `Agentfile` per agent, one `compose.yaml` per team, then `manager up`. No orchestration code. [→ Compose a team](docs/reference.md#compose-a-team)
- **Every run answers two questions: may it, and what did it do?** Each task gets its own tools, permissions and usage record. [→ Manager and the application](docs/reference.md#manager-and-the-application)
- **Agents write code in a sandbox, not in your checkout.** On macOS a coder works offline in its own copy of your repository. Its change comes back as a candidate, after your own test command has passed if you set one. [→ Give an instance a development copy on macOS](docs/reference.md#give-an-instance-a-development-copy-on-macos)
- **Agents work as a team.** One agent hands work to another through Manager, a reviewer on a different model reads the change, and `manager trace` shows what each one spent. [→ Send a change to a reviewer](docs/reference.md#send-a-change-to-a-reviewer)
- **Watch an agent work, live.** While a run is still going, `manager events --ag-ui` prints each command an agent runs in its copy of your repository, and how it ended, as open AG-UI events that any dashboard can read. [→ Follow a run as AG-UI events](docs/reference.md#follow-a-run-as-ag-ui-events)
- **Use the logins you already pay for.** A Claude subscription, a ChatGPT sign-in or API keys, mixed in one team. [→ Logins and secrets](docs/reference.md#logins-and-secrets)
- **You hold the authority.** Permissions, limits and accounting live in Manager, outside any prompt, so a model cannot talk its way past them. The one exception is an Actor you give your own shell. [→ Task limits](docs/reference.md#task-limits)

## If you know Docker

| Docker | Manager |
| --- | --- |
| `Dockerfile` | `Agentfile`: one agent's engine, model, permissions and tools |
| `compose.yaml` | `compose.yaml`: the team, its roles, identities and the Actors that pair them |
| A service | An Actor: a registered agent, such as Bob working as a reviewer |
| A container | A Process: one task an Actor runs, or the worker that keeps it online |
| Secrets kept out of the image | The private connection file: logins, keys and paths, kept on your machine |
| `docker compose up` / `down` | `manager up` / `manager down` (`down` stops idle workers and keeps the history) |
| `docker ps`, `logs`, `stats` | `manager ps`, `logs`, `stats` |

Where the analogy stops: the engine of an agent runs as a plain process on
your machine. Only its shell commands are isolated, in a Docker container
or, on macOS, in a sandboxed copy of your repository, unless you grant one
Actor your own shell.

## The declarations

A coder and a reviewer, from [examples/review](examples/review/). The
coder's `Agentfile.coder`:

```yaml
version: 1
driver: docker-agent
model: anthropic/claude-sonnet-5-5
permissions: [mcp.call]
mcp: {manager: [shell]}
```

`Agentfile.reviewer` differs only in its model, `openai/gpt-5`. The team's `compose.yaml`:

```yaml
version: 1
# A reviewer reads only changes of its own Identity, so one Identity holds both Roles.
identities: {dev: {}}
roles:
  coder:
    brief: Make the requested change in your copy with manager.shell, test it, and report what you changed.
    permissions: [mcp.call]
  reviewer:
    brief: Read the staged change with git diff --cached, run its checks with manager.shell, and report your findings.
    permissions: [mcp.call]
assignments: {dev: [coder, reviewer]}
networks:
  local: {services: [manager]}
actors:
  coder: {identity: dev, role: coder, agentfile: Agentfile.coder, connection: coder, networks: [local], instances: true}
  reviewer: {identity: dev, role: reviewer, agentfile: Agentfile.reviewer, connection: reviewer, networks: [local], instances: true}
start: [coder, reviewer]
```

The private connection file, which stays on your machine:

```yaml
# Store privately, mode 0600, at the path manager connection path prints here.
version: 3
accounts:
  claude: {provider: anthropic, driver: docker-agent, executable: /absolute/path/to/docker-agent, config_dir: /absolute/path/to/anthropic-profile}
  openai: {provider: openai, driver: docker-agent, executable: /absolute/path/to/docker-agent, config_dir: /absolute/path/to/openai-profile}
connections:
  coder:
    actor: coder
    identity: dev
    role: coder
    accounts: [claude]
    networks: [local]
    mcp: {manager: [shell]}
    # On macOS the copy runs in the macOS sandbox, offline, but every shell
    # grant still names a local Docker install and image.
    shell: {executable: /absolute/path/to/docker, socket: /absolute/path/to/docker.sock, image: "sha256:replace-with-the-full-local-image-id", persist: true}
    development:
      app: {root: /absolute/path/to/your-repository, branch: main}
  reviewer:
    actor: reviewer
    identity: dev
    role: reviewer
    accounts: [openai]
    networks: [local]
    mcp: {manager: [shell]}
    shell: {executable: /absolute/path/to/docker, socket: /absolute/path/to/docker.sock, image: "sha256:replace-with-the-full-local-image-id", persist: true}
    development:
      # The gate runs as you, outside the sandbox, on the candidate commit
      # before the reviewer reads it.
      app: {root: /absolute/path/to/your-repository, branch: main, gate: [make, test]}
```

These make two Actors, `coder` and `reviewer`: the Identity `dev` in each
Role, on Claude and on an OpenAI model. Store the connection file where
`manager connection path` says. Then, on macOS, `manager up` from
`examples/review` registers and starts both, and `manager ps` shows them.

## How work flows

One piece of work through a team: a coder changes code in its copy,
Manager turns exactly that change into a candidate commit, your gate (your
own test command) checks it, a reviewer reads it, and the candidate comes
back.

```mermaid
sequenceDiagram
    actor You as You or your application
    participant M as Manager
    participant C as Coder Actor
    participant G as Your project gate
    participant R as Reviewer Actor
    You->>M: Run a task on the coder and capture its changes
    M->>C: Start a Process with only its granted tools
    C->>M: Shell commands edit and test in its sandboxed copy
    C-->>M: Answer
    M->>M: Capture the change, committed or not
    M-->>You: Answer and the ID of the change Manager captured
    You->>M: Review that change on the reviewer
    M->>M: Stage exactly that change and build a candidate commit
    M->>G: Only if you granted a gate, run it on that commit as you, outside the sandbox
    G-->>M: Exit status 0 so checks passed
    M->>R: Start the review in a fresh review copy
    R-->>M: Answer after reading the staged diff
    M-->>You: Answer and candidate ID
    You->>M: manager candidate ID FILE
    M-->>You: Git bundle to fetch into your repository
```

## Architecture

Manager's parts on one machine, and what it calls outside itself.

```mermaid
flowchart TB
    you["You or your application<br/>[Person or software system]<br/>Declares the team, chooses the task, the Actor and when"]
    connections["Private connection file<br/>[Your machine, mode 0600]<br/>Grants and logins"]
    repo["Your repository<br/>[Git]<br/>Source of every copy"]
    subgraph manager["Manager [Software system: one Go executable on your machine]"]
        cli["CLI and application API<br/>[Container: Go]<br/>Commands, sessions, and tasks as JSON or MCP over stdio"]
        runtime["Runtime<br/>[Container: Go]<br/>Admits each task, starts its Process, keeps Agents online"]
        registry["Registry<br/>[Container: private JSON files]<br/>Actors, grants and revisions for each project"]
        tools["Tool server<br/>[Container: Go, MCP over stdio]<br/>The tools an agent may call, such as shell, send and read"]
        shells["Shells<br/>[Container: a Docker container, the macOS sandbox, or your own shell when granted]<br/>Run an agent's commands"]
        records["Records<br/>[Container: private files]<br/>Process history, usage, run records and candidates"]
    end
    engines["Engines<br/>[External system: Docker Agent or Claude CLI]<br/>Run model turns with only the tools Manager grants"]
    providers["Model providers<br/>[External system: Anthropic, OpenAI, ChatGPT]<br/>Serve the models on your own logins"]
    gate["Project gate<br/>[External system: your command, run as you]<br/>Decides whether a candidate is good"]
    you -->|"Commands, sessions and tasks"| cli
    cli -->|"Runs, stops, inspects"| runtime
    runtime -->|"Reads, saves state"| registry
    registry -->|"Reads grants and logins"| connections
    runtime -->|"Writes what ran and spent"| records
    runtime -->|"Starts one per task"| engines
    engines -->|"Model calls"| providers
    engines -->|"Calls tools"| tools
    tools -->|"Runs commands"| shells
    repo -->|"Copies are made from it"| shells
    runtime -->|"Runs on a candidate"| gate
    records -->|"A candidate comes back"| repo
```

## Install and first run

Build Manager from source with Go 1.25.0 or newer until the first release publishes downloads.
It is one executable for macOS and Linux.
The example team runs offline, with no model key.

```sh
git clone https://github.com/Adaptify-Org/manager && cd manager
go build -o bin/manager ./cmd/manager && export PATH="$PWD/bin:$PATH"
export MANAGER_HOME="$(mktemp -d)"
cd examples/team && manager up && manager ps
```

## Everyday commands

| Command | What it does |
| --- | --- |
| `manager up [ACTOR ...]` | Register the team in `compose.yaml` and start its Actors |
| `manager ps` | Show every Actor, grouped by project, ready, online or working |
| `manager inspect ACTOR --check` | Show an Actor's purpose, tools and connection, and check its login |
| `manager session ACTOR` | Talk to a model Actor at your terminal |
| `manager run ACTOR --json` | Run one task from a JSON request on stdin |
| `manager trace ID` | Follow one request through every teammate it reached, with what each spent |
| `manager candidate ID FILE` | Write a checked candidate's Git bundle to FILE |
| `manager down` | Stop the team's idle workers and keep its history |

## What works today

Manager is a preview for one machine, macOS or Linux. Engines run as
processes on your machine. An agent's shell commands run in a Docker
container, in a sandboxed copy of your repository on macOS, or, only when
you grant it, directly as you. Nothing deploys across machines yet.
See [what Manager supports](docs/reference.md#what-manager-supports), the
[engines and logins](docs/reference.md#logins-and-secrets) and the
[plan](docs/PLAN.md).

## Read more

- [The whole reference](docs/reference.md)
- [Install](docs/reference.md#install)
- [Commands](docs/reference.md#commands)
- [Compose a team](docs/reference.md#compose-a-team)
- [Running a task from an application](docs/reference.md#running-a-task-from-an-application)
- [Review an instance's changes](docs/reference.md#review-an-instances-changes)

## License

Apache 2.0: [LICENSE](LICENSE), [third-party notices](packaging/THIRD_PARTY_NOTICES).
