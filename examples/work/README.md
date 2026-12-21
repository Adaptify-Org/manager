# Personal task workspaces

Run `manager` (or `manager tasks`) in a terminal from the directory where you want to organize work.
To try it from a source checkout without installing anything:

```sh
go run ./cmd/manager
```

Browsing and editing Markdown require no provider. **+** starts a conversation in a new untitled task. On an empty tree, **Enter** does the same. You can also use `manager tui`, `manager harness`, `manager --shell` or `manager --chat-only` to start immediately. There is no separate assignment step. Before you send the first message, **here** marks the task that owns this conversation. Use `/tasks` then **e** to give it a useful name. The title is not copied from a private prompt.

New Live Bash tasks start from committed HEAD at a standalone Git root or blank outside Git. Existing uncommitted changes stay behind. If the repository cannot be copied, use **b** to start blank. New chat-only tasks start blank and reopen without a shell or automatic file context. Tasks, their documents, and their conversations are private to the local Manager home and launch folder. Bash is not a sandbox.

- **n** creates a root from the launch repository’s committed HEAD. Requires a standalone Git root with a local commit (no linked worktrees, submodule imports or LFS downloads). Uncommitted files stay behind. **b** starts blank, even outside Git. Each root is a private Git directory without a remote. The same canonical launch folder and Manager home find the same roots.
- **a** adds a child, **e** edits. One line works. Ctrl-J adds a newline, Ctrl-T inserts optional Desk headings, Enter saves. Use arrows to navigate, **r** to read changes from disk, **m** to cycle through nearby Markdown, **w** for the workspace location. A child shares the root checkout, not a new working directory. **q** exits.
- **Enter** or a click on the task name reviews the task’s access mode. **y** opens the current task’s latest private chat on the configured connection or starts one if none exists. **f** starts fresh. Account and model checks still apply. Opening does not send a prompt. `/tasks` returns when idle. Close terminal tabs and finish drafts first.
- **p** detaches a subtree, moving its task documents and children to another checkout. **h** seeds the remaining files from committed HEAD (empty for a blank project without a commit). **w** explicitly carries shared working changes, deletions and new nonignored files outside `.work`, including other tasks’ edits. It does not preserve the staging split. No code change is removed from the original; no chat history is transferred. Check relative references after a move. These are independent copies, not confidentiality boundaries or a merge workflow. Nothing is committed or pushed automatically.
- **c** asks what should survive. **k** keeps a local Markdown takeaway, **n** means nothing new. Neither publishes, closes children nor deletes a checkout. **c** on a closed task reopens it.

## Come back to work

Open a task in the tree to return to its conversation. **f** in the access review, `/clear` and `/fork` stay within that task. `/sessions` lists histories in the current scope. `manager -c` and `manager --resume ID` from the launch directory search matching saved chats, including task checkouts. Use the same connection, model and access flags. An ambiguous ID does not select a different chat. A changed account cannot open a saved conversation.

Older personal chats get their own **Original folder** task on verified resume or update. They retain their original directory, permissions, history, Desk and session ID. No copies, file moves, inferred assignments or background migration. They may still edit the **same underlying files**; their Markdown entries are separate and do not isolate that directory. Use **w** for both locations. A chat still running the older build can use `/update` when idle.

Registered Actors, scripts and piped prompts, intentionally ephemeral sessions and explicit `--repo` copies keep their existing behavior. The shared Board stays separate; `/board` opens it. Task selection alone never publishes anything or sends a model turn.

## Leave a window without stopping work

Interactive `manager`, `manager tasks`, and regular full-screen partner chats use a private tmux server. Install tmux in a standard location. Close the outer terminal or press **Ctrl-B**, then **d**, to detach. An active turn, its tools and any shell access stay live; this is **not** a stop or a pause. From the same launch folder and Manager home:

```sh
manager windows       # list attached and detached windows here
manager attach        # reconnect if exactly one is detached
manager attach ID     # choose a detached window by its listed ID
```

Use `/quit` to end a chat deliberately. In a task chat `/tasks` also ends that chat and releases its workspace for the launcher. `q` in a standalone launcher exits it. `manager -c` resumes saved history, not a running process. Scripted, plain and ephemeral runs are not persistent windows. Registered Actors use `manager actor attach`. A reboot or loss of the private tmux server is not a detach.

On an orderly task exit after work started, Manager records a small private handoff for that task: turns started, whether the last turn was unfinished, and up to eight file paths observed by the local change tracker. This is not a complete diff or proof of success. The next task turn, including a fresh one, gets those facts with its brief. No extra model call, transcript, Desk or tool output is included in the handoff. Leave next steps and evidence in the task’s own Markdown. Closing the task clears its handoff. A forced kill cannot run exit cleanup.

## Ordinary files

```
<checkout>/
  .work/
    TASK.md
    design.md
    tasks/keyboard/
      TASK.md
      results.md
  src/ ...
```

The workspace is the root. Only `.work/TASK.md` and nested `tasks/<slug>/TASK.md` are task entry points. Other files are artifacts. Use a short lowercase ASCII slug (letters, digits, hyphens or underscores; start with a letter or digit). The UI reads up to 16 KiB per entry, 64 levels and 4,096 tasks / 4 MiB total. `.closed` is an empty marker. No task content database. A broken or unsafe tree is reported as unavailable; fix its files in the collection shown with **w** and refresh. Replacing a task directory can start a fresh private history.

The partner gets the selected entry, bounded ancestor text and open child labels as context, not grants. Links aren’t automatically fetched. The Desk is chat-specific. Bash can read or edit `$MANAGER_TASK` directly and create child files, without starting helpers. Live Bash runs as you, with file and network access. The workspace lock coordinates this launcher only, not external editors or other shells. Workspace documents are ordinary files, not private conversation storage; review before sharing or committing.

## Fresh review, only on request

In a task chat `/goldfish` opens a tool-free second opinion. Write a question and use Enter to review the payload. Only **y** sends it, using the active model/account, which may cost money. Only this entry and question go with the reviewer instructions: no parent, transcript, Desk, previous review, automatic diff, link traversal or shell. Paste the particular evidence you want checked into the question. **s** saves a reply as a separate Markdown artifact, Esc discards it. No registered Actor is launched. This is fresh context, **not** automatic model tiering or a token budget.

## Repeat offline

From this source directory with Git, tmux and Python 3 installed:

```sh
mkdir -p bin
go build -o bin/manager-tasks ./cmd/manager
python3 -B examples/work/check.py bin/manager-tasks
python3 -B examples/work/check_window.py bin/manager-tasks
python3 -B examples/work/check_navigation.py bin/manager-tasks
go test -race -count=1 -run '^Test(TaskStart|WorkOutline|WorkWindow|TaskTree|TaskWorkers|TaskRunner|TaskHandoff|OutlinePrefix)' ./internal/cli ./internal/direct
```

The terminal check uses a private socket, temporary home, disposable repository, scripted loopback HTTP replies and a fake credential. It tests wiring, not judgment, review quality or token savings.

## Left panel and decision requests

With work in this folder and at least 108 columns, the default is **Tasks | Chat | Agent**. Before opening a chat, the launcher shows the selected task’s Markdown in the middle. At 78–107 columns chat and task details take turns next to the tree. On smaller screens use `/tasks`. `/board` opens the separate Board.

- **here** is the current conversation’s task, not the highlighted row. Highlighting another row only changes the preview.
- Click a task name or press **Ctrl-T**, **↑/↓**, **Enter**. **←/→** step through branches; clicking a triangle folds it. Moving the cursor previews the task on the right. **Esc** returns to chat. For an unopened task, **y open** resumes its own conversation or starts it, **f fresh** starts another. Confirming access does not send a model turn. A new workspace can use a verified saved connection from the launch folder, not its shell trust or chat. If there is no usable choice, select the connection when prompted. Existing account and model checks still apply.
- In a persistent Manager window, moving to another root keeps the old conversation, draft and any running turn live. Click **Back** above the tree or **Ctrl-T** then **b** to return to the launching pane. Select an open task to switch directly to its live pane. **Ctrl-B** then **w** also lists panes as tmux windows, including the original task. An agent in a different Manager window is identified by its window ID, not taken over. Use that window, or `manager attach ID` if detached.
- A parent and its children share one checkout and take turns writing. To switch within it, finish the turn, drafts and terminal tabs first. The review says the current session will end. Cancelling leaves it in place. On confirmation, the launcher checks the exact target again after releasing the prior lease. If another task in that checkout owns the lease, return to that task first.
- **busy** means a turn is in progress; **idle** means the session is open but not in a turn. The model appears alongside the task when space permits and in its preview. **held** means a lock or its owner could not be resolved to a current task. A saved history alone is not a running agent. These are local observations, not proof of progress or supervision.

The chat refreshes the tree locally on navigation, tool and turn completion, and about every three seconds. **r** refreshes explicitly. A worker or person may leave `Needs decision: one concise question` in `TASK.md`. Replace with `Decided: outcome` when resolved. The first nonempty matching line at the left margin of any open task counts, including literal examples at that margin. A `?` is visible even on folded branches. This is state, not an instruction, alert subscription, wake-up or new authority.

On an ordinary model turn the parent gets at most three direct child questions (up to 180 characters each), a count for the whole subtree, and at most twelve child labels. Deeper issues contribute a count, not the question or an agent log. No automatic escalation, delegation, paid inference, or proof of continuous supervision. Native replay avoids appending an unchanged task block each turn; prefix reads may still cost tokens. The Claude Code path rebuilds each turn from original exchanges and includes the current brief. No cache-hit rate is guaranteed.
