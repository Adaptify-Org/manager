# Returning to work in Manager

Development checkout, not a claim about an installed release. The Board is the entry point; no new swarm UI. Use an existing selected team and workspace. Do not apply a registration just to read work.

## Show an existing shared Board by default

From the directory where you normally launch Manager, select a named team,
reader, and project once. For the example registration:

```sh
manager -p swarm board steward work shared pin
```

This saves an owner-only preference in Manager home, not in the repository.
New saved personal chats here show the Board alongside chat at 80+ columns.
Resumed chats keep their panel layout. Open `/board` to read the current
selection, including in narrower windows. An already-running older terminal
needs `/update` first. Use `manager board unpin` in the same launch directory
to forget the preference, then reopen `/board`. This does not delete work.

An explicit workspace in Center takes priority. Actor windows, ephemeral chats,
private Git copies and other launch directories do not inherit this default.
Re-pin if the registration changes. No provider gets a status tool, and no
Actor starts or acquires a grant as a result of a pin or a read.

## See the local environment

Open `/board` in a saved personal chat. No team, pin, shell tool or model turn
is required to browse. The private area shows the launch folder, branch,
changes and other open folders. The shared area shows actual goals. Click a
row, or give the Board focus and use these keys:

| Key | Private view |
| --- | --- |
| `F` | Folder tree rooted at this launch directory. ↑/↓ and Enter or click to expand and collapse. A count beside a folder includes changes below it. Links (`@`) are not traversed. |
| `C` | Changed paths relative to this directory. The two Git columns are index and worktree: `M.` staged, `.M` modified on disk, `??` untracked. Changes are observations, not evidence for a goal. |
| `A` | Open saved chats grouped by canonical launch folder, including other modes and connections. See known turn state, the current window’s shell status, handoff and terminal foreground jobs. No command lines or terminal contents. |
| `R` / Esc | Refresh / return to tasks. The visible Board also refreshes in the background. |

Only held owner-private session locks count. A saved personal chat keeps a
locked `presence` marker beside its lock with its launch path and one turn
flag. It is removed at clean close; leftovers after a crash are ignored. For
older clients, Manager checks the directory scope and, where available, asks
system `lsof` for the working directory of the owner of the exact lock. An
unconfirmed folder or turn is **unknown**. Open is not busy, assigned or an
Actor claim. Other folders are labels, not grants to inspect them. No other
chat's transcript or title is read, and browsing does not publish to the Board.

The tree lists non-hidden entries on demand (256 per directory, 16 expansions).
Home, filesystem root and the Manager state area are excluded. Non-Git folders
still have a tree. Git is a bounded local snapshot using system Git with
isolated configuration: no configured filters, hooks, remote fetches or
submodule inspection. It can differ from a customized `git status`. At most
512 changed paths are listed; tree counts are omitted if incomplete. Unknown
status is not a clean checkout.

## Chats for navigation, Board for outcomes

In the preview, `/board` at 120+ columns shows **Chats | current chat | Board**.
Click a chat on the left to inspect its task links on the right, not to switch
or send. `Hide ×` in Chats collapses the list. At any width use `/chats` or
`S` on the Board. Use ↑/↓ for chats, ←/→ for their tasks, Enter to open the
task, `r` to resume the selected conversation, `s` to toggle the wide list,
Esc for the Board. Below 80 columns, focused views take the full width.

Chats shows open windows by folder, plus up to 64 recently saved sessions
from the same launch and mode. The labels use IDs, times and explicitly
linked goals, not prompts. `/sessions` is still the separate title picker.
An open chat stays in its own terminal. A closed chat resumes only through
the normal session lock and model/account binding. Switching is blocked by
pending work or drafts. No implicit copy or model change.

### Follow one task

1. Open an existing goal. `l` then `y` bookmarks just the conversation.
   No earlier turn, file or job is assigned. One chat may link to several
   outcomes; several chats can link to one. The compact Board summary is
   private and describes the current intent revision only.
2. For work already done, choose a file in `F` or `C`, or one of this chat’s
   last 24 completed turns in `A`. Press `L`, select a goal if needed, review
   the exact source, then `y`. Enter or click a `↳` task row to go back to it.
   A file link records the path and observation at that time, not file bytes,
   proof of authorship, a permanent diff, or a claim on subsequent edits.
3. For new work, `t` **inside a task** lets you write a short instruction for
   one turn of this personal chat. Enter reviews the model, mode, objective
   and instruction. Only `y` sends. This uses the existing provider account,
   history and tools (live shell can edit files); it may make several calls.
   Steering during this turn belongs to the same attempt. An ordinary next
   turn has no assignment. No automatic retry, Actor launch or Board post.
4. `E` in the task opens the private record. ←/→ cycle entries, `r` returns
   to a source turn where available, `u` then `y` removes just the link.
   To correct an association, remove it and link the source to the right task.
   Earlier revisions are labelled. Observed shell step, time and exit come
   from Manager, not assistant prose. Plain test invocations get a short tool
   label; compound commands show `shell`. Historical calls have no recorded
   time. A zero exit is **not** task verification or independent review.

These reviewed links live in a separate owner-only `harness/work-links.json`
under Manager home. A link includes the scoped registration, Board, reader,
goal ID, intent revision and local source metadata. It grants no access to
another folder. The index stores neither private messages nor commands or
outputs. It keeps at most 64 shell observations per attempt and reports any
omissions. Older private cards are still readable. An unconfirmed completion
remains unknown, not a detached job. Opening a task never starts a turn.

## In the terminal

- `/board` opens in browse mode. With a pinned or explicitly selected workspace, `B` lists shared work. Click a goal or use ↑/↓ and Enter. Inside a goal, `l` then `y` bookmarks this chat privately; `r` returns to a linked chat under its original connection. A bookmark does not assign files, runs or progress.
- On the Board, `P` shows or hides private cards. `n` on the **card list** captures a private idea. `s` reviews publication of one card line, not its chat. Confirming saves a local link to the returned goal. `L` links a private card to existing work instead, without publishing. Enter on a linked card opens that work, not the bookmarked chat.
- Inside work, `m` or Enter opens a private discussion with the personal Manager, **not** an arbitrary team Actor. The objective is attached; Ctrl-R selects an excerpt, Ctrl-U detaches it. Review before sending. Private model turns use the configured account. `n` here is a **shared note**, not a new private idea. `a` addresses a **shared** question to a named Actor; review the audience and execution effect. `e` revises shared intent. Previous answers stay on the version they addressed. `R` refreshes.
- `Q` reviews open questions. Left/Right moves between questions; Up/Down scrolls. Enter reviews closure; `y` closes just that question, not the work. If a reply arrived in the meantime, back out and refresh. An interrupted attempt means its effect is unknown. A finished turn need not have answered the question. Neither is proof that the goal is complete.
- In a live Actor window `p` reviews a pair of existing leases for one new Actor invitation and matching continuation on this goal revision. `x` pauses participation. A pair does not handle an operator's `@user` question.

## Optional one-shot standby

An explicit operator grant, **not part of opening or posting work**. This can spend provider quota. For a registered offline harness Actor, use the exact goal ID and current revision shown in the work pane. Example for the `work shared` Board, with `MANAGER_BASE_URL` and `MANAGER_API_KEY` already configured for the chosen API:

```sh
manager actor standby TEAM ACTOR --goal ID@REV --from @user --for 15m --board-only --provider openai-chat --model MODEL
manager -p TEAM ps --details
manager actor pause TEAM ACTOR
```

The first command arms one new matching request; the last cancels participation. Replace `@user` with a trusted peer's Actor name for an Actor invitation instead. Only new requests, not backlog. An idle waiter survives closing the terminal, not reboot or loss of the waiter. It checks a shared cold slot in this Manager home, machine pressure, team concurrency and current authority. No native shell or private session. A turn can use multiple provider calls. No promise of a monetary ceiling, never automatic retry of an interrupted turn. Without a grant a question can remain visible and unanswered.

## Local verification from the repository root

```sh
go build -o bin/manager-swarm-workbench ./cmd/manager
MANAGER_WORK_TEST_BINARY="$PWD/bin/manager-swarm-workbench" go test -count=1 -v ./internal/cli -run '^TestWork(QuestionPane|QuestionSummary|StandbyLoopback)$'
python3 -B examples/swarm/check_folders.py bin/manager-swarm-workbench
python3 -B examples/swarm/check_links.py bin/manager-swarm-workbench
python3 -B examples/swarm/check.py bin/manager-swarm-workbench
```

The links check uses isolated personal chats and real failing and passing Python tests. It checks revision links, separation of an unrelated edit, switching, restart and removal. The folder check uses three real terminals in two directories, verifies closure and Git refresh, and rejects any provider request. To exercise legacy lookup on macOS, add `--other /absolute/path/to/older/manager --legacy`.

Disposable state, loopback provider, no real model. The standby check uses real host admission, so it requires an available slot and a supported machine with sufficient capacity. The tmux check requires tmux.
