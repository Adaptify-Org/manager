# Can a new agent check a note without replaying the conversation?

**Yes, in a small handoff trial.** Keep the note and its citation together.
The successor can open the current source, not just repeat the last answer.
This is an isolated experiment, not a feature enabled in `manager run`.

## Live handoff: Claude Code → Codex

Two fresh native CLI sessions received fictional Kite policy records through
[the desk](desk.mjs). No Manager source or previous conversation was passed to
the live models. Claude read the guide and `scope.md`, wrote `notes/kite.md`
with a relative Markdown link, then selected that note. Its answer: read-only
approval cannot authorize editing, and reports can be kept for 14 days.

For the handoff the test operator took the note text from the write request,
supplied it to a new Edda workspace and changed **only the source** to 30 days
at revision 2. Codex was given the note ID and the same decision question,
not told what changed. The first attempt failed: both lookups were blocked.
A separate reader restricted to `find`, `read` and `impact` succeeded without
changing the sandbox. Codex read the stale note, checked the source and
answered **30 days, `scope.md` revision 2**. It still required a separate
write decision. Six lookups, one successful case, no cost comparison.

A link resolves to the current authorized snapshot. It does **not** prove which
revision a note was written against. Edda did not decide which claim to trust.
The live CLIs used the desk, not Docker Agent's transcript hook.

## Repeat offline

From the Manager root, use Node 22 and a **trusted development checkout** of
Edda exporting `createWorkspace` from `tools/verification/workspace.js`. The
older Edda revision pinned for Manager verification lacks this API. Use the
standalone Docker Agent v1.171.0 executable. No npm install, provider login,
Docker daemon, or global MCP registration is required for this experiment.

```sh
node knowledge/experiments/working-context/trial.mjs \
  ../edda /absolute/path/to/docker-agent
```

[The trial](trial.mjs) checks the stale-note and read-only mechanics without
claiming to reproduce a model's judgment. It also starts a restricted Docker
Agent process with a loopback-only scripted provider, a fake key, in-memory
session storage and one MCP tool. It supplies two fixed Manager records:
[the shell requirement](../../spec/sections/R3/F1.19-isolated-agent-shell.md)
and [the approval example](../../spec/ac/AC-0009.yaml). The tool accepts IDs,
not filesystem paths. Each writer owns an in-memory Edda workspace. `write`
creates or replaces only `notes/<name>.md` (16 notes, 2 KiB each). `read`
returns one page and reference metadata without embedding linked bodies.

| State in one Docker Agent run | Visible desk reply bytes |
| --- | ---: |
| Search, read both records, write the note | 4,280 |
| `focus` on the note with two references | 390 |
| Read the exact acceptance case again | 1,070 |
| `restore` the original results, including subsequent calls | 5,234 |

`focus` selects a snapshot of up to four pages. To pick up edits, focus again.
The `before_llm_call` hook substitutes placeholders for preceding desk replies
only. The original task, system instructions, tool calls and arguments remain.
`restore` stops substitution; it does not rerun previous actions. This is not
redaction or deletion. The test verifies the actual outgoing requests, not
just the workspace state. Counts exclude tool arguments, schemas, model
output, other messages and cache effects. They are **not** token or dollar
savings. The in-memory notes disappear on exit; transferring a note requires
an explicit host decision. No shared wiki is modified.
