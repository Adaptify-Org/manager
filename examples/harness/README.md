# Direct Manager harness

Run `manager tui` from any directory with a configured provider.
Plain `manager` opens the [task tree](../work/README.md). Press **+** for a new conversation or open an existing task. `manager -c` resumes a matching saved chat.
Press **Tab** to open the Actors dashboard and return to the same conversation.
Click the top-left label when Tab completes a path. Scroll with the wheel,
drag to copy, or use `/select` for native selection and Esc to resume. `manager harness`
opens the same interactive UI and remains the entry point for scripts. New sessions use the
[embedded GoHand runtime](../../third_party/gohand/README.manager.md) with
Manager’s TUI, explicit provider selection, shell permissions,
credentials and local session storage. This is not a new Actor driver. The
runtime is built into the same executable; no GoHand or Freehand installation
is needed. `/help` shows the runtime. `-c` and `--resume` keep the saved
runtime, so older sessions still run on Manager’s [classic loop](../../internal/harness/harness.go).
Use `--classic` to start a new one. There is no automatic engine, account or model fallback.

The [entry point](../../internal/direct/run.go) is also available from source
with `go run ./examples/harness` instead of `manager harness`. It does not resume a Codex, Claude Code or Freehand session. `--claude` launches the official Claude Code client separately for each turn.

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
in the full-screen UI, `manager tui` can remember a folder's connection after
an explicit choice. With an existing Manager sign-in, choose ChatGPT or
the configured loopback gateway at first launch. `manager --setup` reopens
setup; `--chatgpt` or `--provider openai-chat` selects a connection directly.
A changed saved account requires setup again. Explicit API configurations,
noninteractive tasks and Classic do not use this picker.

Unset `MANAGER_BASE_URL`, `MANAGER_API_KEY` and `MANAGER_MODEL` for this
mode. Noninteractive or ephemeral chats require prior login. API keys and
credentials from other clients are never substituted. Manager stores its own
OAuth grant under `$MANAGER_HOME/harness/chatgpt` (default
`~/.manager/harness/chatgpt`), owner-only and **unencrypted**. Unsandboxed
live Bash can access user files, including this directory. Login state is
separate from chat history. Logout does not erase chats. Token refresh keeps
the registration; a new registration after logout cannot resume old sessions
or inherit their shell grants. `--chatgpt` uses GoHand, not `--classic`.

## Use a Claude Pro or Max plan with Claude Code

Use an up-to-date, unmodified `claude` installation and a personal Claude.ai
login. This connection runs the official client, not CLIProxyAPI or the
Anthropic API-key adapter. **Before sending anything, turn off usage credits
in [Claude Settings → Usage](https://claude.ai/settings/usage) if you do not
want extra charges.** Manager cannot enforce your plan's spending controls.
Model availability, usage limits and charges are determined by Anthropic.

```sh
claude auth login                     # only if needed; choose Claude.ai, not Console
claude auth status                    # check the profile locally
manager --claude                      # sonnet; asks separately about live Bash
manager --claude --chat-only          # no Manager tools
manager --claude --model opus         # aliases: sonnet, opus, haiku, fable
manager --claude --model claude-opus-5-5 --effort high   # full model ID and effort
manager --claude --model opus -c      # resume in the same folder and access mode
manager --setup                       # optionally remember Claude for this folder
```

Unset the three `MANAGER_*` API variables described below. An absolute
`CLAUDE_CONFIG_DIR` selects a non-default Claude Code profile. Manager runs
`claude auth status --json` and requires a first-party Claude.ai Pro/Max
sign-in. It checks the CLI profile and reported account before submitting,
without reading OAuth tokens. A changed identity cannot resume an existing
chat. There is no API-key or gateway fallback. Do not switch profiles while
a request is running. This check is not a guarantee of how the client bills.

In `/model`, use ← → to select Claude when available. Switching continues
the conversation and requires fresh live Bash consent. Each turn sends Manager's
completed exchanges and the new request on stdin to a fresh restricted CLI
process. Native session persistence, built-in tools and ambient MCP servers
are disabled. Only explicitly available Manager tools are bridged over a
private per-turn socket (live tools require `/usr/bin/nc -U`). This is not
an OS sandbox. Client logs, managed settings and retention remain under
Claude Code's control. Queued messages start follow-up turns; there is no
mid-turn injection. `/usage` shows the last completed CLI turn, not an
invoice.

Claude chats work like ChatGPT chats where the official client allows it:

- **Models:** an alias follows the client's latest model; a full ID such as
  `claude-opus-5-5` is passed through unchanged. Anthropic and your plan
  decide whether it is available. `/model` and `manager harness models
  --claude` list what the client reports for your login: its aliases, then
  the full IDs they resolve to. Manager asks the client without sending a
  prompt, and shows only the aliases if the client cannot answer.
- **Effort:** `--effort` or `/effort` with `low`, `medium`, `high`, `xhigh` or
  `max`. `default` leaves the choice to the client.
- **Images:** `@image:path` in a live chat sends that turn's files to the
  client as stream-json input. Earlier images are replayed as text only.
- **Terminal sharing:** the same `terminal_read` and `terminal_propose`
  grants as GoHand, bridged over the private per-turn socket.

Native mode still does not support private Git copies, Classic, request
tracing, compaction or GoHand context editing, because the client runs its
own loop.

## Recover a paused sign-in

In the partner TUI, `/login` shows instructions for the current connection.
Sign in **in another terminal**, using the same account. Direct ChatGPT uses
`manager harness login`; Claude Code uses `claude auth login`; gateway users
renew the upstream credential in the gateway. Never paste credentials into
chat. If the composer contains a draft, press Esc first. For a paused
request use `/retry`, then `y` to continue, or Ctrl-C to stop. A retry can
incur charges. Pauses last at most ten minutes, subject to earlier turn
deadlines. A GoHand retry resumes the rejected model request without
re-running previous tools. Claude Code can retry only before tools or
streamed text; after that, check any changes before resubmitting. A turn
that already ended cannot be resumed with `/retry`. No unattended sign-in
or fallback to another account. Noninteractive tasks fail instead of waiting.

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
# New private task. Answer y to enable Bash in its workspace.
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

**Live shell.** New saved interactive personal chats start in a [task workspace](../work/README.md). Answer `y` or `once` to enable Bash for the new task, or press Enter for chat only. `--chat-only` bypasses shell trust. A new Live Bash task uses a copy of committed HEAD or a blank checkout outside Git, not the launch folder’s uncommitted files. A resumed older folder chat keeps its original location and shell settings. Scripts and `--ephemeral` keep using the launch directory; `--ephemeral` neither reads nor saves preferences. Edits are immediate.
This is **not a sandbox**: commands can also use the network, read files
outside the directory (including stored credentials), and send results to the
model. Use only with a trusted model and project. The shell gets basic
environment variables such as PATH and HOME, not the provider key variables
or shell startup scripts. `--shell` grants this access without prompting;
noninteractive input and `-p` otherwise have no live shell. New GoHand live
sessions include a regular `AGENTS.md` from the working directory in the first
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
normally has a 120-second timeout. Live Bash leaves text up to 16 KiB unchanged. For longer text up to
256 KiB it folds adjacent repeated lines and previews the beginning, a middle
excerpt near a diagnostic if available, and the end. If the preview itself
would be as large as the original, Manager returns the text intact instead
of spending a recovery file on it. With an intact saved original, Manager
can fold matching verbose Go test lines, group repeated `rg -n` paths while
keeping every match, or show a missed `fatal:` line on nonzero exit.
These are display changes only. When text is omitted,
Manager can show a path to the original combined stdout/stderr (up to eight
0600 files in a private temporary directory per live session). These files
may contain sensitive output, are accessible to the same user, and are removed
on normal session exit, not necessarily after a crash. Binary and oversized
output uses the bounded 64 KiB head/tail fallback without saving a file.
Exit status stays separate. One-shot
GoHand runs with `--shell --ephemeral -p` can set `--shell-timeout-s N` (1–900)
for longer builds. A model can shorten but not extend this limit. External
job deadlines still apply. Chat-only and isolated sessions have a four-minute turn
limit. Chat-only has no shell; the isolated copy permits up to 12 shell calls
per turn. GoHand supports multiple calls in a response, executed **in order**
through Manager's shell, not concurrently. For headless tasks, commands and exit
codes appear on stderr. A failed turn can leave real edits behind. This command
doesn't load a team's credentials, budgets or permission grants. It does not
write to a registered Actor’s usage ledger. The model sees its prior results
and append-only runtime notes, not a new synthetic user request on every call.

For local Bash, Manager reports a signal observed on the shell itself or an
I/O wait that outlasted the shell. The latter is not a preview size limit.
Neither an exit code nor a signal alone establishes an out-of-memory kill.
When a deadline expires, the result can explain a shorter requested timeout,
an ignored `timeout` field (GoHand expects `timeout_s`), or a request above
the host limit. The Claude Bash bridge rejects out-of-range timeouts before
execution. These notices do not change shell streams or retry commands.

## Saved conversations and recovery

Use `/clear` in Chat and confirm with **y** to start with empty context on the
same model and connection. Esc cancels. Saved conversations remain available in
`/sessions`; ephemeral history cannot be recovered. The draft, Board, files
and running terminal tabs stay intact. Live Bash stays enabled, but chat-specific
sharing grants and undo history reset. Finish queued work before clearing.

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
Enter to review. Use **← / →** to browse configured
connections (ChatGPT, Claude or Gateway). Only the active tab loads its catalog. Switching
connections does not change the folder default. `/model EXACT_ID` stays on
the current connection, even for an ID missing
from the catalog. For example, `/model gpt-6.3-astra` requests that exact ID;
it does not grant access. Press **y** to confirm or Esc to cancel. With an
unsent draft (including after a failed request), press Esc first, then use
`/model` and return to the draft with `i`. `--plain` supports `/models`
and `/model EXACT_ID` as separate commands.

**`/model` continues the chat. `/clear` starts fresh.** A model change on
the same connection keeps the session ID, history, working replay, Desk,
undo stack and usage. It updates the saved model binding, not the endpoint,
credentials or effort. Resume with the new model ID. Live Bash requires
fresh approval; Actor attachments, status and terminal grants close.

Changing connections asks before making the conversation available to the
new provider. Manager saves a continuation under the destination connection
and leaves the original saved chat intact. The next request uses the working
view, including prior messages, tool observations and any agent edits. The
full private exchange history stays available for restore. The Desk is copied
separately, not automatically inserted into a request. No extra inference
runs to switch or summarize. Either agent can edit its working context during
normal turns when enabled. Old commands are history, never executed by the
switch. Account usage, provider credentials, native reasoning, inline image
bytes, independent Board events and local traces aren't imported. Reattach
images if needed. The destination uses its own credentials, protocol, default
effort and context limits. To resume, use its connection flag and model ID.

A normal interactive loopback gateway launch remembers the new model in
this folder after its first successful turn. `--ephemeral`, `--model` and
explicit Manager credentials do not update the gateway default. For Classic
or a private Git copy, start a new launch with `--model EXACT_ID` instead.
A provider can reject an ID with `model_not_found`; check `/models` or ask
for the correct deployment ID. There is no automatic model substitution.

**Reasoning effort.** Type `/effort` and press Enter to see the current request
and choose a level with the arrows and Enter. Or type `/effort high` directly.
Levels are `none`, `minimal`, `low`, `medium`, `high`, `xhigh` and `max`.
`/effort max` requests `max` explicitly, not an alias for `xhigh`. If your
model only supports up to `xhigh`, use `/effort xhigh`. `/effort default`
restores the connection default. This changes future Chat requests without
clearing history. During a turn the setting queues locally until idle; `/unqueue`
cancels the last queued change. It survives `/clear` and `/update`, not a fresh
launch. This requires GoHand Chat Completions or Responses (including ChatGPT);
individual models may reject a level. No model or account switch is automatic.

**Model discovery.** `/models` or `manager harness models` asks the configured
endpoint for its catalog. Use explicit credentials or a previously confirmed
interactive gateway. No completion or automatic selection. Listing is the
first provider catalog page, not proof of available quota or access. Start a
new session with `--model EXACT_ID` to test a different model. Use `--effort
high` (also `none`, `minimal`, `low`, `medium`, `xhigh`, `max`) to request a reasoning
level for GoHand Chat Completions or Responses. Provider and model support
varies. No switch of models, accounts or providers on failure. These options
are per invocation; `--setup` is the explicit way to change a saved gateway
choice.

## Terminal pane

Click **Terminal**, type `/terminal` in the full-screen chat, or press **Ctrl-]**.
The bottom pane starts your interactive `$SHELL` in Manager's launch directory.
It is your local shell, not a sandbox or the model's Bash tool. It can run
startup scripts and change real files even with a chat-only provider.
Click or hover over Chat to switch focus. In shell input mode,
Ctrl-C and Tab go to the shell. **Esc** switches to normal mode, where
**j/k**, arrows and Page Up/Down scroll and typing or pasting cannot run
a command. **i** resumes shell input. Hover from WRITE focuses Terminal in input mode.
Click the terminal mode badge to toggle without sending a key. Alternate-screen
programs like Vim keep Esc, as do tabs handed off by older terminal hosts. Drag the divider to resize. Use **+** for another tab, **−**
to collapse, **□** to maximize/restore and **×** to close. Commands keep running
when hidden, but tabs do not survive quitting Manager. For an update,
return to chat and use `/update` instead. Compatible builds keep the same shell
processes, jobs, screen buffers, tabs and dock height. The original process
owns the shells until you quit; only the new interface runs the chat. Each
tab returns to **Private**. Automatic restarts wait while tabs are open.
If the replacement lacks live-tab support, Manager returns to the old UI.

For this checkout, type `make bench` in the pane and follow its confirmation
and hidden token prompt. Never type credentials in the chat composer.

- **Private** by default: terminal input and output aren't automatically sent
  to chat. Drag to copy just the output you want, then paste it in your draft.
- In a live GoHand session click **Private** to cycle through **AskRead**
  (request a snapshot), **AskBoth** (also propose one line), then Private.
  Switch focus back to chat before asking the agent. Each request needs a
  separate click; Esc declines. Paste only into an empty shell prompt, never a
  password prompt or interactive program. Manager does not press Enter for you.
- Keep secrets out of shared output. Approved snapshots can enter model context
  and history. These controls do not restrict separate live Bash access to
  files or processes. Closing a tab is not a guarantee that detached jobs stop.

## Working interactively

### Focus and navigation

Chat, side panels and the docked terminal use the full workspace width with aligned outer borders. Bright edges mark the focused pane; dim edges mark the others. A maximized shell uses every column.

Drag the **↔** divider left or right to resize Chat and Agent/Board. Drag the
**↕** line above Terminal up or down for shell height. The side split uses the
same saved preference as `/split`; `/split auto` restores automatic sizing.
Switching between Agent and Board keeps the divider in place in both modes.
The badge below your draft shows **WRITE** or **NORMAL**. Click the shortcut
next to it to switch modes without sending the draft.

Assistant prose wraps at up to 68 columns. Dense paragraphs and long list
items get visual breaks at sentences, or at clauses and word boundaries in
very long sentences. Code blocks and tables can use the full pane. Your terminal
profile controls font size and line spacing. Copying the full reply preserves
the original Markdown. In Chat normal mode, press **c** or click **c Copy**
to copy the entire message at the center of the visible page, including text
above and below the screen. At the bottom it picks the newest visible message.
An in-progress answer copies the text received so far.

The highlighted label at the top tells you where input goes: **WRITE · Chat**,
**NORMAL · Chat**, **NORMAL · Agent**, **NORMAL · Board**, a menu, a review,
or the local terminal. Click a pane or a visible action. Click a menu row
to select it, then **Choose** to run it; click a connection tab to browse it.

- **i** enters input in the focused pane. **Esc** returns to normal mode.
  Chat writes a message; Board writes a private idea. Agent is read-only:
  **d** switches between Summary and Details, **Enter** returns to chat. In Personal
  Manager, Esc keeps the draft for **i** and a second Esc closes the panel.
  In Center lists **i** opens Find and **I** lists unavailable projects.
  Input highlights borders and the mode badge without changing the background.
  Set `NO_COLOR` to disable color. Reviews keep their own controls.
- Rest the pointer over Chat, Agent/Board or Terminal for
  200 ms to focus it. Mouse focus carries the current mode to the next pane.
  Press Esc to leave input mode before hovering into a shell. A keystroke cancels a pending switch. Click or
  use **Alt + arrows** (or Alt-h/j/k/l) for immediate focus. In normal
  mode, **Space**, then arrows or h/j/k/l highlights a destination; Enter selects it, Esc cancels. Left/right also move directly
  between chat and the side pane in normal mode. Up/down scroll or select.
  Click a tab to change it, Inspect to open, or Hide to close. Movement
  never opens, hides or switches tabs. Alt-direction keys are reserved in
  the shell; unmodified shell keys stay with the foreground program.
- Click a pending question or press **Enter** on its preview. With a draft,
  use **Esc**, then **Enter** in normal chat. Opening a review is not approval.
- In a maximized shell, click **Chat** to return. The terminal badge shows
  whether the shell is accepting input.

### Capture ideas while the partner is working

Click **Board** or choose `/board` without interrupting the current turn.
At 80 columns or wider Board is a tab beside Agent. Click a tab to switch.
Click **New idea** or press **i** or **n** to write a private note. Esc
pauses a new idea in memory for this chat; **i** resumes it. Enter saves it.
**Esc** from the list returns to chat with the cards still visible. On narrower terminals Board uses the full screen. Queued messages
still run as usual.

| Key | Action |
| --- | --- |
| `i` or `n` / `e` | New or edit. Enter saves locally. Ctrl-J adds a line. |
| `c` | Move the current unsent draft to a private card. |
| `w` / `r` | Save the current or last request with its chat ID / return to that chat when idle. Only saved sessions can be reopened, with the original connection and workspace restrictions. |
| `↑` `↓` / `v` | Select a card / read its text and last handoff status. |
| Enter | Park the previous focus and copy this card to an empty draft. Review before sending. This neither switches chats nor stops a running command. |
| `p` / `d` / `x` | Park / mark done / delete after confirmation. |
| `s` | Review a [shared goal](../../README.md#shared-goals) for the workspace open in Center. No run. |
| `t` | Choose a team's one-shot model Actor. Review the card and destination. Only **y** sends and may incur costs. Open Center for the reply or **x** there to cancel. |

A one-shot handoff sends card text, not the chat, files, shell grant or board.
Its reply is in Center, not stored on the card. For collaboration with retained
findings use a shared goal instead. Neither mechanism starts an idle worker pool.

Cards are private, unencrypted, owner-only `tasks.json` alongside the session
folders, shared across chats in the same directory and workspace/protocol
scope. Up to 16 KiB per card and 4 MiB total. Deleting a chat does not delete
cards. A bookmark is not a checkpoint of files or an unfinished turn. In
`--ephemeral` cards last only for this terminal; confirmed sharing and sending
still leave the terminal. Close and reopen the menu to refresh external edits.

### Chat and team controls

- **Actor messages:** [connect multiple live terminals](../partner-messages/)
  with `/connect TEAM ACTOR`. `/reply` reviews an incoming Actor question;
  `/connect off` disconnects. Unlike `/team`, messaging requires a registered
  MCP Actor and a separate confirmation, and can incur model usage.

- **Inspect the partner:** click **Inspect** or use `/inspect`
  for the current action, public progress notes and recent work, newest first.
  Timeouts, stopped actions and nonzero shell exits stay visible. Click
  **d Details** or press **d** in Agent normal mode for timings, tool numbers,
  exit codes, input size and session details. Press **d** again for the summary.
  The timeline keeps the last 24 tools in the current or last turn, without
  copying commands or raw tool output. Scroll without losing the current action;
  click **↑ Latest** in the dock or press **Home** with Agent focused to
  return to the newest result. At 80 columns or wider, commands and
  inspections share a right panel. Once opened, it stays beside the chat.
  Press Esc to dismiss a command and return to chat with live status still
  visible. Scroll either pane with the wheel. Click **Hide** or use `/hide`
  from chat to reclaim the full width. Narrow screens use a full-width
  view instead. Ctrl-C still interrupts a running turn.
  During work, `/help`, `/usage`, `/usage all`, `/context` and `/context full` also work.
  Usage and history show completed turns only, not the in-flight response.
  `/update` schedules a restart when busy. `/reply` is available for
  pending questions.
  Inspecting sends no request.
- **Queue slash commands:** while working or grouping messages, choose a
  command marked **Queue** (e.g. `/model`, `/model EXACT_ID`, `/sessions`,
  `/trace`, `/undo` or `/team NAME`) and press Enter. Commands appear above
  the composer. `/unqueue` removes the last one. They stay local, separate
  from messages, and run in order after all follow-ups, with the partner
  visible, input empty and other menus closed. Existing confirmations still
  apply. Interrupting a turn, a failed turn or switching chats clears the
  remaining commands. `/quit` cannot be queued.
- **Group sentences:** in the partner TUI, press Enter after each sentence.
  After two seconds without edits, the entered sentences go together as one
  message with line breaks. Unsubmitted text stays in the input. Press Enter
  on an empty input to send now. Ctrl-J inserts a newline without queuing.
  While idle, Ctrl-C returns a pending group to the draft. In a live turn,
  consecutive follow-ups share a **You** label until the partner posts
  progress or a reply. This does not change delivery timing.
- **Steer:** the same grouping works while the partner is busy. The newest
  queued sentences appear above the input. Press ↑ on an empty input to
  recall the last sentence, or the last undelivered group once released. If your latest active message scrolls
  out of view, a preview appears under the title. **Double Enter** stops an
  active GoHand model request and sends the correction in the same turn,
  replacing the unfinished reply. Both requests may incur usage. A single
  Enter waits for the next model request. Neither interrupts a running tool
  batch or repeats completed tools. On Claude Code or after a final reply,
  queued messages start follow-up turns. Ctrl-C interrupts; it does not undo
  file edits.
- **Questions and decisions:** A live partner can ask one yes/no question
  with `ask_user`. An empty composer shows a centered preview. If you're
  typing, a highlighted alert leaves your draft alone. Click the alert, use
  **Esc** then **Enter** from chat, or choose `/answer` to review. Choose **y** or **n**, or **Esc** for later.
  An answer returns to the model as a tool result, not a permission grant.
  Ctrl-C stops the turn. Questions time out after ten minutes or an earlier
  turn deadline. Plain messages never create buttons. Chat-only sessions,
  headless tasks and isolated Actor replies do not get the question tool.
  In focused reviews, click a button or use Tab / arrows / h and l, then
  Enter. Later, Close or Cancel is selected initially. Use j/k to scroll.
- **Local builds:** Click **Versions** or choose `/versions`. In the focused dialog, **u** restores the preceding build,
  **i** installs the latest enrolled build, and Esc cancels. `/rollback`
  and `/install` open individual reviews. `/undo` is still for file edits.
  While working, `/versions` is for inspection. Changing the launcher
  affects all terminals; the idle restart guards still apply. No downloads.
  `manager versions`, `manager rollback` and `manager install` work from a
  shell; the latter two switch immediately. For maintainers, after testing
  a trusted build, `manager versions add ABSOLUTE_PATH SHA256` enrolls it
  without installing. Up to five SHA-256-pinned local builds are kept in
  the private `.manager-versions` directory beside the launcher. No rolled
  back version is reinstalled automatically by the watcher.
- **Update:** `/help` shows the running build ID. `/update` compares the
  executable at the original launch path with that build. If different,
  it saves and resumes this session with the same access mode (including
  Live Bash), without a second confirmation. If busy, enter `/update` once:
  the verified build waits for the current turn, follow-ups, draft and
  earlier queued commands. `/unqueue` cancels it. A failed or interrupted
  turn, switching sessions, or replacing the selected build cancels the
  queued restart. Pasting `/update` alone opens the menu; press Enter to
  select it. The terminal
  may briefly clear when the new process starts. Manual updates, automatic
  restarts and resuming a saved chat remember whether the side panel was
  open and whether it showed Agent or Board. Below 80 columns the dock waits
  for more room. Older saved chats default to Agent. The Team tab still
  needs a fresh `/team NAME` grant. Only use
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
  Click **Usage** in the right panel or enter `/usage all` for local saved
  chat totals across folders and models, grouped by registration or API
  connection. The current account appears first. No provider request is
  made. Cached tokens are included in input. This is not a plan balance.
  The rolling seven days cover turns saved in the last 168 hours. Undated
  older totals are excluded; resuming or forking never re-dates a turn.
  Deleting a chat removes its counters. Ephemeral chats and separate Actor
  and Personal Manager requests aren't included.
- **Account plans:** In **Usage**, click **Check plans** or focus the tab
  and press **r**. Confirm once with **y** (Enter cancels). **Recheck** or
  **r** refreshes immediately until you switch chats or restart Manager.
  Opening the tab still makes no provider request. Manager asks installed
  Claude Code clients for `get_usage` without a transcript scan (default,
  `CLAUDE_CONFIG_DIR` and `~/.claude-*` profiles with rate-limit reports)
  and the current Codex CLI for `account/rateLimits/read`. Clients manage
  their own sign-ins. No model prompt or account switch is needed.
  For unmatched enabled `claude-*.json` and `codex-*.json` sign-ins under
  `~/.cli-proxy-api`, Manager checks private files only and sends the existing
  access token directly to its provider (`api.anthropic.com` or `chatgpt.com`)
  without redirects or gateway token refreshes. The panel shows percentages
  **left** and local reset times. These are provider windows, not the local
  rolling total. A failed quota check is not evidence that a plan expired.
  Repeat the action for a fresh snapshot. Manager's separate ChatGPT login
  and generic API keys are not used to query subscriptions.

## Working context

- `/context` shows the working note, visible exchanges and last reported model input.
- `/context full` shows the original successful prompts, commands, outputs and answers, without
  changing what the model sees.
- `/context restore` removes the note and restores all exchanges for replay.

These are local commands; no request is sent. Both views survive restart unless you use `--ephemeral`.

Fresh live GoHand shells include a small initial workspace snapshot: launch
directory, OS, effective UID, selected executable names found or missing on PATH,
and up to 24 top-level names (no home listing; dotfiles except `.git` omitted).
The `box` section reports Manager architecture (and a different Linux Bash
architecture when detected), logical CPUs, workspace filesystem space and write
access, and whether a non-loopback interface is up. This is not an internet
connectivity test. Linux reports visible finite cgroup v2 CPU, memory and swap
limits; zero host swap takes precedence. macOS reports physical RAM, not a
process allowance. A known turn deadline is shown in UTC; a command timeout is
not a task deadline. Unknown limits are omitted. These facts do not grant access.
This is startup data, not instructions or a live inventory. No shell command or
extra inference request runs to collect it. Tool schemas reflect the actual grants.

With Chat Completions and context edits enabled, the agent can edit the JSON
`{"items":[...]}` in `"$MANAGER_TRANSCRIPT"` during a live shell call
(`../transcript.json` in an isolated copy). This includes delivered requests,
follow-ups and completed batches. The agent can drop superseded instructions,
reorder complete exchanges, summarize in assistant text, or revise paired tool
output (marked `[excerpt]` or `[agent summary]`). It cannot forge user text,
add calls or change runtime grants. The active batch is appended after the edit.
Agents are pointed to the Desk for prose and to the read-only
`"$MANAGER_ARCHIVE"` (JSONL of every completed exchange) for anything dropped.
The older `"$MANAGER_NOTE"` replacement still works but is no longer advertised.
No format or cadence is required. Only successful turns commit changes.

Live GoHand shells with context editing enabled also have a read-only `history`
tool. `{}` lists recent revisions, `{"query":"label"}` searches session records,
`{"ref":"r2"}` shows ordered before/after references and new text, and
`{"ref":"m7"}` reads the seventh original message. `r2.1` is the first derived
message of revision `r2`. A later edit can refer to `r2.1`. Links identify the
input to the edit, not a claim that every line supports every conclusion.
Records are paged at 8 KiB; pass the returned byte `offset` for more. Edits and
automatic compactions get links automatically. A rejected edit is rolled back
without repeating completed tools. The history tool does not read other sessions,
private terminal buffers, credential configuration, or arbitrary paths. Its
results are conversation data, not permissions. `--ephemeral` does not persist it.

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

Live Responses (including ChatGPT) and Anthropic Messages project complete
native groups as `{"items":[{"ref":"m1","preview":"..."}]}`. Keep, drop or move
refs, or replace a group with `{"text":"shorter assistant note"}`. The current
request, follow-ups and active batch stay outside the file. The next request
uses the edited prefix. In Claude Code, edit `{"items":[...],"note":"..."}`
to select prior exchanges, omit tool observations or stub an output with one
`[trimmed]` line.
This takes effect next turn, not inside Claude’s running tool loop. Both
formats support `MANAGER_NOTE`. Automatic Board events get no edit files.
See [replay boundaries](../../docs/context-management.md#replay-boundaries).
 `-compact=false` disables working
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
