# Install Manager

From this directory, copy the executable to your account and add it to
the current shell's search path. Check for an existing `manager` before
replacing it.

**Upgrading from direct Codex or Claude drivers** requires a new state
directory. Preserve the old binary and registry for historical records.
Use a separate `MANAGER_HOME` for the new build and its clients, then
register the converted teams. Old connection lists and driver definitions
are incompatible. Saved workspaces and approvals stay in the old home.

**Upgrading from a version 1 or 2 `connections.yaml`**: Manager reads only
`version: 3` and refuses the old forms with `connection_requires_version_3`.
Nothing is converted. Rewrite the file by hand as the section
"Upgrade to a version 3 connections.yaml" of docs/reference.md in the
Manager repository shows. Saved workspaces keep their keys; queued inbox
messages start a new queue. The connection no longer lists models, which
was the spend control on a pay-per-token account: a request may choose
any model of an approved account's provider. Restart online Agents and
approve remembered requests again.

```sh
mkdir -p "$HOME/.local/bin"
install -m 755 ./manager "$HOME/.local/bin/manager"
export PATH="$HOME/.local/bin:$PATH"
manager --version
```

Keep the `export PATH` line in your shell profile if that directory is
missing in new terminals. The offline sample needs only the Manager executable.

## Run the sample

```sh
cd examples/team
manager plan
manager up
manager ps
manager compose ps
manager down
manager ps
```

The local echo worker needs no model key. The sample registers three
Actors and starts two Processes. Use `manager ps` anywhere to list every
registered agent in unarchived projects. Use `manager ps -a` to include
archived projects or `manager compose ps` for just this team. Run
`manager down` before removing the executable. Use `manager archive team`
to hide this example and `manager restore team` to show it again.
Manager keeps registrations and history in its state directory, which
defaults to `~/.manager`.

Use `manager ps --check` to check local capacity and engine availability.
Checks never send model prompts or test quota. Use `manager inspect
team/alice-review` to see the agent's purpose and effective access.
`manager rename team Reviews` changes the displayed project name.
Existing application selectors keep their original keys.

## Teammate approvals

Choose `request` in place of `send` on the asking Actor's Manager MCP
tools and private profile for operator-controlled messages. Keep the
recipient on `send`. Review pending requests with `manager permissions`,
then `manager approve ID` or `manager deny ID`. Use `--run` for the current
Process. `--always` previews a private override before confirmation.
Use `manager revoke ID` to disable a grant.

## Optional application tasks

After running provider tasks, use `manager stats --since 24h` to rank
Actors by measured tokens. Run `manager stats ACTOR` for request context,
tool counts and reported cost estimates. A dash means unavailable.
Use `manager stats --by request` to include delegated work, then
`manager trace ID` to see a request tree. `manager stats --since today`
uses the same midnight UTC boundary as optional daily task budgets.
Run `manager stats --live` to watch active tasks and completions. Ctrl-C
stops the display. For five JSON snapshots use `manager stats --live
--count 5 --json`. Running tasks show partial counts. Provider totals
arrive at completion. The rough context
sizes in `trace` never count toward a budget.

## Docker Agent model tasks

Install a standalone [Docker Agent binary](https://github.com/docker/docker-agent/releases/tag/v1.171.0).
The `examples/tasks` directory binds an Actor to one native model.
From that directory, register with `manager -p support compose apply`.
Use `manager -p support connection path` to locate the private host file.
Use `connections.example.yaml` as its template and set mode `0600`.
Under `accounts`, set `executable` to the absolute path of `docker-agent`
and choose a dedicated private directory for `config_dir`. Use
`driver: docker-agent` in the Agentfile and the account, and set the
account's `provider` to the part of the Agentfile's `model: provider/model`
before the slash.
If using an API key, put its assignment in `agent.env` there with mode
`0600`. Manager passes this file to Docker Agent, which can also consult
its own credential sources. Each Docker Agent instance gets a temporary
home. Each request gets a restricted session and a separate working directory.

`manager -p support connection check chat` verifies the binding and runs
`docker-agent doctor` locally to see that the model's credential is
present, without sending a prompt. When ready to
send a real request and incur provider usage, run
`manager -p support run chat --json < request.json`. Use a fresh
request ID for a new task.

### Keep the Agent online

From `examples/tasks`, run `manager -p support up chat`. Check the
`STATE` and `ACTIVITY` columns in `manager -p support ps`. An online,
idle Agent can accept work and sends no prompts between tasks.
Registration alone leaves the Actor available for one-shot requests.

Set `strategy` under `actors.chat` in `compose.yaml` and run `up chat`
again after stopping the old Agent. Choose `always` (default) to stay
online until stopped, `on-demand` to release with `manager -p support done chat`
after the whole assignment, or `idle` with a separate `timeout: 30m`.
Only `idle` accepts `timeout`. Task deadlines are separate.

Use `manager -p support stop PROCESS_ID` to cancel an active task.
Once the Actor is idle, `manager -p support stop chat` takes its Agent
offline. The registration and persistent workspace remain available.

### Allow model selection

The private `company-chat` connection can list more accounts, one per
provider login, such as an `openai` account or a `claude` account. Each
turn runs on an account of its model's provider. Only add one if it may
use the instance's conversation, working files and permitted tools, and
if any of its provider's models may run there: the connection names no
models. Add the account under `accounts` and to the connection's list.

```yaml
accounts:
  main:
    provider: anthropic
    # driver, executable and config_dir as before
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

The Agentfile's model stays the default. Restart an online Agent
after changing the binding. Check `manager -p support inspect chat --check --json`.
Choose a model with a top-level `"model": "openai/gpt-5"` in a JSON
request, and an `account` only to choose among accounts of one provider.
Omit both for the default. A failed turn never switches accounts.

## Attach a read-only volume

From `examples/volumes`, run `manager compose apply`. Adapt
`connections.example.yaml` at the private path from `manager connection path`.
Use mode `0600` and list only text files that can be shared with a model.
Run `manager mount reader docs:/workspace:ro --save`. Inspect the result
with `manager mount reader`. In `manager session reader` ask for
the names in `/workspace`, a literal text search or the Git status of
listed files. Git inspection requires a repository with a commit and
`/usr/bin/git`. A separate operator decision releases a file such as
`/workspace/README.md` to the provider. To detach, run
`manager unmount reader /workspace`.

## Real model teams

From `examples/providers`, run `manager -p providers compose apply`.
Use `manager -p providers connection path` to locate the private file.
Adapt `connections.example.yaml` for your two Docker Agent accounts,
then protect the file with mode `0600`. The sample grants both providers
permission to exchange questions, which can incur usage charges.

Run `manager -p providers ps` to see the registered team. Use
`manager -p providers run ACTOR --json` for a single task or
`manager -p providers start ACTOR` to keep an Agent online.
An external client can start `manager -p providers mcp guest` as its
stdio server for the duration of a session.

For a conversation, run `manager -p providers session codex`. Send EOF
to end it. Use `--detach` to print a session ID and `--resume ID` to
reconnect. Detached conversations keep their last 16 successful turns
within 64 KiB of memory until `--close ID`, 30 minutes idle or shutdown.
Each turn resends that context and may consume provider usage.
