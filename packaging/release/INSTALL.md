# Install Manager

From this directory, copy the executable to your account and add it to
the current shell's search path. Check for an existing `manager` before
replacing it.

**Upgrading from direct Codex or Claude drivers** requires a new state
directory. Preserve the old binary and registry for historical records.
Use a separate `MANAGER_HOME` for the new build and its clients, then
register the converted teams. Old connection lists and driver definitions
are incompatible. Saved workspaces and approvals stay in the old home.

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
--count 5 --json`. Provider totals arrive at completion. The rough context
sizes in `trace` never count toward a budget.

## Docker Agent model tasks

Install a standalone [Docker Agent binary](https://github.com/docker/docker-agent/releases/tag/v1.171.0).
The `examples/tasks` directory binds an Actor to one native model.
From that directory, register with `manager -p support compose apply`.
Use `manager -p support connection path` to locate the private host file.
Use `connections.example.yaml` as its template, set mode `0600` and
set `executable` to the absolute path of `docker-agent`. Use the same
`driver: docker-agent` and `model: provider/model` in the Agentfile and
private connection. Choose a dedicated private directory for `config_dir`.
If using an API key, put its assignment in `agent.env` there with mode
`0600`. Manager passes this file to Docker Agent, which can also consult
its own credential sources. Manager creates a fresh home for each task.

`manager -p support connection check chat` verifies the binding and runs
`docker-agent version` locally. When ready to
send a real request and incur provider usage, run
`manager -p support run chat --json < request.json`. Use a fresh
request ID for a new task.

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
Adapt `connections.example.yaml` for your two Docker Agent profiles,
then protect the file with mode `0600`. The sample grants both providers
permission to exchange questions, which can incur usage charges.

Run `manager -p providers ps` to see the registered team. Both
model Actors start on demand with `manager -p providers run ACTOR --json`.
An external client can start `manager -p providers mcp guest` as its
stdio server for the duration of a session.

For a conversation, run `manager -p providers session codex`. Send EOF
to end it. Use `--detach` to print a session ID and `--resume ID` to
reconnect. Detached conversations keep their last 16 successful turns
within 64 KiB of memory until `--close ID`, 30 minutes idle or shutdown.
Each turn resends that context and may consume provider usage.
