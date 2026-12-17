# Direct Manager harness

Run `manager` or `manager tui` from any directory with a configured provider.
Press **Tab** to open the Actors dashboard and return to the same conversation.
**F1** switches views even when Tab completes a path. Scroll with the wheel,
drag to copy, or press **F2** for native terminal selection. `manager harness`
opens the same interactive UI and remains the entry point for scripts. New sessions use the
[embedded GoHand runtime](../../third_party/gohand/README.manager.md) with
Manager’s TUI, explicit provider selection, shell permissions,
credentials and local session storage. This is not a new Actor driver. The
runtime is built into the same executable; no GoHand or Freehand installation
is needed. `/help` shows the runtime. `-c` and `--resume` keep the saved
runtime, so older sessions still run on Manager’s [classic loop](../../internal/harness/harness.go).
Use `--classic` to start a new one. There is no automatic engine, account or model fallback.

The [entry point](../../internal/direct/run.go) is also available from source
with `go run ./examples/harness` instead of `manager harness`. It does not use a Codex, Claude Code or Freehand session.

## Use a ChatGPT plan directly

```sh
manager harness --chatgpt             # first interactive launch opens browser sign-in
manager harness --chatgpt -c          # same directory, model and workspace mode
manager harness models --chatgpt      # list models for this sign-in
manager harness login                 # sign in separately or renew authorization
manager harness status                # local registration status, not a quota check
manager harness logout                # revoke and clear Manager's plan tokens
```

`--chatgpt` (also `--provider chatgpt`) uses OpenAI Responses directly and
requests `gpt-6.3-astra` with `--effort high` by default. Choose your account
in the browser. Approve only a **Manager** sign-in you started. No completion
is sent until you submit a message. The model and effort are requests, not
entitlements. Use `/model` to change models or `--model EXACT_ID` at launch.
Repeat `--chatgpt` and any model override to resume. After an in-chat switch,
use the new model ID on resume. This is separate from the Codex gateway;
plain `manager harness` does not automatically select this login.

Unset `MANAGER_BASE_URL`, `MANAGER_API_KEY` and `MANAGER_MODEL` for this
mode. Noninteractive or ephemeral chats require prior login. API keys and
credentials from other clients are never substituted. Manager stores its own
OAuth grant under `$MANAGER_HOME/harness/chatgpt` (default
`~/.manager/harness/chatgpt`), owner-only and **unencrypted**. Unsandboxed
live Bash can access user files, including this directory. Login state is
separate from chat history. Logout does not erase chats. Token refresh keeps
the registration; a new registration after logout cannot resume old sessions
or inherit their shell grants. `--chatgpt` uses GoHand, not `--classic`.

## API keys and the local gateway

If all three Manager provider variables are empty, an interactive terminal can
also offer an existing loopback `/v1` gateway (`KB_OPENAI_BASE_URL` and
`KB_API_KEY_OPENAI`). Press Enter for the displayed model or type another model ID. `/quit` cancels.
The choice is remembered in this directory for the same gateway and key.
No provider request is made by the prompt.
The selection does not change your saved Actor, model or login.

For explicit configuration or piped input, set `MANAGER_BASE_URL` to a trusted OpenAI-compatible API root ending in `/v1`,
`MANAGER_API_KEY` to its matching key and `MANAGER_MODEL` to an available model
that supports function calling. The default adapter appends `/chat/completions`.

`--provider openai-responses` uses the Responses API at `<base>/responses`.
`--provider anthropic` uses Messages at `<base>/v1/messages` (supply the API
root with or without the trailing `/v1`). Both require explicitly configured
Manager credentials, not browser login or the interactive gateway fallback.
Use the same flag when continuing. Protocols do not share shell trust or sessions.
Anthropic uses a streaming request even if terminal streaming is disabled.
These are API-key adapters, not ChatGPT, Claude Code or Codex account integrations.
HTTPS is required except on loopback. Redirects are rejected. An endpoint
may forward requests to a paid external model even if it runs on localhost.
Never paste a key into the chat or store it in a repository.

```sh
# Work in this directory. Answer y to enable the live shell.
manager harness

# Do not offer a shell.
manager harness --chat-only

# Continue here, choosing the same access mode, or select a saved ID.
manager harness -c
manager harness --resume SESSION_ID

# No persisted chat or development copy.
manager harness --ephemeral

# Single task, with explicit Manager provider variables. Use -p - for stdin.
manager harness -p 'Explain this Go expression: a[:len(a):len(a)]'

# macOS: authorize an offline development copy of a trusted local Git branch.
manager harness -repo . -branch "$(git branch --show-current)" -patch "$HOME/manager-review.patch"
```

**Live shell.** No Git repository, branch or patch is needed. Interactive
`manager harness` asks before allowing Bash to run as your user. Answer `y`
to trust this folder for the selected model and connection, `once` for this
launch only, or press Enter for chat only. `manager harness --setup` changes
these choices. `--chat-only` bypasses shell trust. Only interactive launches
use preferences; `--ephemeral` neither reads nor saves them. Commands start
in the launch directory, see uncommitted files and change real files immediately.
This is **not a sandbox**: commands can also use the network, read files
outside the directory (including stored credentials), and send results to the
model. Use only with a trusted model and project. The shell gets basic
environment variables such as PATH and HOME, not the provider key variables
or shell startup scripts. `--shell` grants this access without prompting;
noninteractive input and `-p` otherwise have no live shell. New GoHand live
sessions include a regular `AGENTS.md` from the launch directory in the first
request (UTF-8, up to 64 KiB, no links). No parent directories are searched.
Chat-only and isolated modes do not load host project guidance. Closing or
interrupting the conversation does not roll back file changes.

Interactive replies stream by default (`-stream=false` for JSON-only endpoints).
The installed interactive command uses Manager’s full-screen chat with Markdown,
a multiline composer (Ctrl-J), `/` commands and a fixed context meter. Esc enters
normal mode, `j/k` scroll, `gg` and `G` jump, `i` writes and `q` quits. Tool
activity stays in the status area. Inspect commands via `/context`, or enable
`--verbose`. `--plain` uses the line reader, as do the source example and pipes.
Ctrl-C during a turn cancels it; commands already executed
may have changed files. `/quit` or EOF closes the session.
`-p` prints the answer on stdout; tool events and diff previews go to stderr.

**Local history.** By default, successful exchanges, tool inputs and outputs,
context edits and private development copies persist under
`$MANAGER_HOME/harness` (default `~/.manager/harness`). These are owner-only,
not encrypted. Use `--ephemeral` if you do not want them retained. To resume,
use the same directory, shell mode, endpoint, credential, model and `-repo`/`-branch` if
applicable. For example:

```sh
manager harness -c -repo . -branch "$(git branch --show-current)"
```

A different account or model cannot continue the saved session. Only one
writer may open it. `--model` explicitly overrides `MANAGER_MODEL`.

**Optional isolated development (`-repo` and `-branch`).** The source must have a
local committed branch. **Uncommitted files are not included.** The private
copy starts at the selected branch and is not refreshed on resume. The tool uses `/bin/sh` from the
repository root each time. It can read or modify the entire private copy, run
installed Go tools and send command output to the chosen provider. Only use a
source you trust and are permitted to share. The shell has no network access,
host credentials or dependency cache. Packages needing external dependencies
may not build. The model endpoint runs outside that shell.

Live sessions have no fixed turn deadline or tool count cap. Each Bash command
has a 120-second timeout and returns up to 64 KiB of output. Chat-only and isolated sessions have a four-minute turn
limit. Chat-only has no shell; the isolated copy permits up to 12 shell calls
per turn. GoHand supports multiple calls in a response, executed **in order**
through Manager's shell, not concurrently. For headless tasks, commands and exit
codes appear on stderr. A failed turn can leave real edits behind. This command
doesn't load a team's credentials, budgets or permission grants. It does not
write to a registered Actor’s usage ledger. The model sees its prior results
and append-only runtime notes, not a new synthetic user request on every call.

## Saved conversations and recovery

Use `/sessions` in the TUI to filter by title, model or ID. Enter opens the
selected session using the current connection and runtime; Esc leaves the
conversation and draft untouched. `/fork` starts a new session from the
current conversation, including its working view and cumulative usage, not
its file snapshots or diagnostic logs. **Live forks share the actual working
folder**; they do not branch your files. Private Git copies cannot be forked
or switched in place: reopen with their original flags and `--resume ID`.

Offline operations make no model requests and require no provider key. They
are scoped to the current directory and mode. Repeat `--shell` for trusted
live conversations; omit it for chat-only, or supply `-repo` and `-branch`
for private workspaces. Add `--provider` when not using Chat Completions.
Place flags **before** the ID. For example:

```sh
manager harness sessions --shell
manager harness --shell --resume ID --fork
manager harness export --shell ID
manager harness delete --shell --yes FULL_ID
```

Export writes JSON with canonical prompts, replies, commands and tool output
to stdout, not credentials, raw provider state or image bytes. It can contain
sensitive data. Use a private destination. Export, delete and tracing from a
second process refuse to open a locked conversation. Deletion requires the
full 16-character ID and removes the private session directory, including
traces and any private Git copy. Export patches before deletion. It never
removes live project files.

**Recovery.** A transient HTTP 503 can trigger one retry of the same provider
request, with the previous tool result still in the request, not another
execution of the command. No retry for 400, 429, partial streams or a server
retry delay over ten seconds. Failed turns do not enter conversation history.
If a first turn fails with tracing or private development enabled, an empty
checkpoint keeps the trace or workspace accessible. Inspect actual files
before manually repeating a failed prompt: changes may already exist.

**Tracing is opt-in.** Start `manager harness --trace` or resume with `-c
--trace`. Use `/trace` to inspect the most recent saved attempt (bounded
preview); `manager harness trace [flags] ID` prints all saved attempts as
newline-delimited JSON after the session closes. Files are owner-only, local
and unencrypted. Each contains the request body, normalized response and
usage when available, time, latency and status (0 for transport failures).
No headers or raw provider error bodies are recorded. Manager omits known
private reasoning fields and inline images, and masks the configured key.
User text, tool outputs and code may still include unrelated secrets. Traces
can grow with conversation length. Tracing is not enabled by `-c` alone and
cannot be combined with `--ephemeral` or `--classic`.

**Change models inside GoHand chat.** With an empty composer, type `/model`
(or `/models`) and press Enter. Type to filter, move with ↑/↓, and press
Enter to review. Or type `/model EXACT_ID` directly, even for an ID missing
from the catalog. For example, `/model gpt-6.3-astra` requests that exact ID;
it does not grant access. Press **y** to confirm or Esc to cancel. With an
unsent draft (including after a failed request), press Esc first, then use
`/model` and return to the draft with `i`. `--plain` supports `/models`
and `/model EXACT_ID` as separate commands.

Switching starts a **fresh chat** without sending a prompt. Saved chats stay
bound to their original model; ephemeral history is replaced. No old history,
usage, traces or undo stack carry over. Live Bash requires explicit approval
for the new model for this chat only. Existing files are unchanged. The
endpoint, credentials, protocol, runtime and effort setting stay the same.
A normal interactive loopback gateway launch remembers the new model in
this folder after its first successful turn. `--ephemeral`, `--model` and
explicit Manager credentials do not update the gateway default. For Classic
or a private Git copy, start a new launch with `--model EXACT_ID` instead.
A provider can reject an ID with `model_not_found`; check `/models` or ask
for the correct deployment ID. There is no automatic model substitution.

**Model discovery.** `/models` or `manager harness models` asks the configured
endpoint for its catalog. Use explicit credentials or a previously confirmed
interactive gateway. No completion or automatic selection. Listing is the
first provider catalog page, not proof of available quota or access. Start a
new session with `--model EXACT_ID` to test a different model. Use `--effort
high` (also `none`, `minimal`, `low`, `medium`, `xhigh`) to request a reasoning
level for GoHand Chat Completions or Responses. Provider and model support
varies. No switch of models, accounts or providers on failure. These options
are per invocation; `--setup` is the explicit way to change a saved gateway
choice.

## Working interactively

- **Inspect the partner:** press **F3**, click **Inspect**, or use `/inspect`
  for live status, elapsed time, recent tool descriptions, queue counts and
  the last reported context use. At 80 columns or wider, commands and
  inspections share a right panel. Once opened, it stays beside the chat.
  Press Esc to dismiss a command and return to chat with live status still
  visible. Scroll either pane with the wheel. Press F3 or click **Hide**
  from chat to reclaim the full width. Narrow screens use a full-width
  view instead. Ctrl-C still interrupts a running turn.
  During work, `/help`, `/usage`, `/context` and `/context full` also work.
  Usage and history show completed turns only, not the in-flight response.
  Other commands wait until the turn is over. Inspecting sends no request.
- **Group sentences:** in the partner TUI, press Enter after each sentence.
  After two seconds without edits, the entered sentences go together as one
  message with line breaks. Unsubmitted text stays in the input. Press Enter
  on an empty input to send now. Ctrl-J inserts a newline without queuing.
  While idle, Ctrl-C returns a pending group to the draft.
- **Steer:** the same grouping works while the partner is busy. The newest
  queued sentences appear above the input. Press ↑ on an empty input to
  recall the last sentence, or the last undelivered group once released. If your latest active message scrolls
  out of view, a preview appears under the title. GoHand delivers text
  between provider requests, after the current tool batch. If the answer is
  already final, a queued message starts a follow-up. It cannot change a
  command that already ran. Ctrl-C interrupts; it does not undo file edits.
- **Update:** `/help` shows the running build ID. `/update` compares the
  executable at the original launch path with that build. If different,
  review the IDs and press `y` to restart into this saved session. The terminal
  may briefly clear when the new process starts. Only use
  a replacement you trust. No downloads or installation. Finish drafts and
  dashboard tasks first. Undo history, temporary team access and dashboard
  chats do not transfer. Ephemeral and private Git chats cannot restart.
- **Read Actor status:** in live GoHand, type `/team NAME` (or use the
  project ID) and confirm with `y`. Ask who's working or blocked. The
  `actor_status` tool shares only Actor names, dashboard states, busy and
  total slots, and permission counts. `/team off` stops future reads; past
  observations remain in history. Selection is local and resets on session
  or model change, fork or restart. This does not restrict live Bash.
- **Files:** in a live workspace, type `@src/ma` at the end of the draft and
  hit Tab. A unique match completes the path, not its contents. Ambiguous
  matches show candidates. Type `@image:screen.png` to include bytes when
  sending a GoHand message (a workspace-relative path without whitespace,
  up to four PNG, JPEG, GIF or WebP files, 4 MB each, no links). Use only
  with a vision-capable model. Images persist in local history and can be
  replayed to the same provider. `/context` shows a placeholder.
- **Skills:** GoHand discovers `*/SKILL.md` in `.agents/skills`,
  `.freehand/skills` and `.manager/skills` inside the live launch directory.
  Names and descriptions enter the initial request, not the full files.
  `disable-model-invocation: true` hides a skill from the automatic list.
  `/skill NAME` fills a draft with the skill path; it does not execute or send.
- **Undo:** `/undo` previews the last tracked live terminal changes. Press `y`
  to confirm or Esc to cancel. Conflicting later edits block the operation.
  File snapshots are in memory for this process only, not saved in model
  history. Only ordinary UTF-8 files up to 1 MiB are covered, excluding links,
  hidden files, common build folders, private-key extensions and Git-ignored
  untracked files. Snapshots are bounded to 64 MiB per scan, up to 50 recent
  changesets. Undo may be unavailable in large workspaces, at filesystem root,
  or in the home directory. Review the paths: other processes can also write
  during a shell call. This is not a general rollback of directories, Git state,
  outside files, network effects, or the conversation.
- **Usage:** `/usage` reports measured session input, cached, uncached and
  output tokens from saved turns, not billing. Missing or partial measurements
  are identified. The footer remains last-request context, not a running sum.

## Working context

- `/context` shows the working note, visible exchanges and last reported model input.
- `/context full` shows the original successful prompts, commands, outputs and answers, without
  changing what the model sees.
- `/context restore` removes the note and restores all exchanges for replay.

These are local commands; no request is sent. Both views survive restart unless you use `--ephemeral`.

With Chat Completions and context edits enabled, during a live shell call, `"$MANAGER_TRANSCRIPT"` points to a temporary file
outside the project. During an isolated call, use `../transcript.json`.
The GoHand projection contains earlier messages as `{"items":[...]}`. The model
may prune or rearrange messages, trim tool output to marked verbatim excerpts,
keep tool requests paired with results, or
write summaries as assistant messages. An optional `note` becomes an assistant
message. The harness reloads validated edits after the batch without changing
the active request or the results still arriving. The original stays
separate from this file. Forged user text, fabricated results, symlinks and
invalid JSON are rejected. Only successful turns commit edits. The working
file is removed after the shell call and never included in the exported diff.

After each successful interactive turn, Manager shows the **last model
request**, e.g. `Context (last input): 153 / 8192 tokens`. It uses the
provider's `usage.prompt_tokens` (or `usage.input_tokens`), including cache
reads as reported. When the provider reports cache hits, Manager separates
cached from uncached input; neither is a price estimate. It is not a sum of turns, a local tokenization or a
prediction of what will fit next. After a tool call, the next decision sees
the last request's measurement, not a count of the new tool output. A
missing count is not presented as measured usage. Restoring
a shortened conversation clears the old count.

GoHand’s adapter checks the same endpoint’s `/models` once on the first task. It looks for `context_window` or `context_length` on the exact
model ID. If neither is available, the window stays `unknown` unless you opt
into a **local estimate**:

```sh
manager harness -model-catalog "$HOME/.codex/models_cache.json"
```

This reads the matching slug's default window only (not the experimental
maximum). An estimate is marked `~` and `(catalog)`, since a different client
can have different limits. No catalog content or credentials from that file
are sent except the numeric estimate. A missing file or unmatched model in an
explicitly requested catalog is a configuration error.

Editable shell projections currently require Chat Completions. Other protocols
retain their own native message formats. `-compact=false` disables working
edits and automatic summarization. GoHand’s context-limit fallback may call the
same model for a summary near capacity or after an overflow. Earlier rolling
summaries remain opt-in with `--auto-compact`. Both can incur extra requests.
A local window estimate is not used as a summary trigger. `/context restore` recovers the original transcript; this
may exceed the provider’s window and does not undo filesystem changes.

Only `--classic` uses the `compact_context` tool and exchange-based history.

## Reviewing isolated changes (`-repo` only)

On normal exit Manager captures a reviewable diff, not an automatic merge.
`-patch` reserves a **new** private file before the first turn and refuses to
overwrite it. Without it, Manager prints a terminal-safe preview on exit.
The original checkout is never the shell's working directory. Git-ignored files
aren't exported and the ordinary Manager capture restrictions apply. Use a new
patch filename on resume and review the cumulative patch before applying anything.

```sh
git apply --stat "$HOME/manager-review.patch"
git apply --check "$HOME/manager-review.patch"
```

Offline verification (no API calls):

```sh
make test-gohand
go test -race ./internal/harness ./internal/provider ./internal/direct ./examples/harness
```
