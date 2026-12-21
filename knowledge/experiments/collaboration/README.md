# Can agents merge findings without deciding which one wins?

**Yes, if each claim has its own identity.** This is a local experiment using
[Yjs](https://docs.yjs.dev/api/document-updates) and the [Edda desk](../working-context/README.md),
not a replication service or a change to Manager's runtime.

See also [the live awareness pilot](awareness.md): what happened when Claude
and Codex could see each other's intended edits before writing?

In the [voluntary commitment follow-up](commitments.md), the agents requested
ownership instead of announcing intent. Both orders of the shared claim worked.

[Manager board trial](manager-board.md): two native agents used Manager's
own optional board to build a narrower board read, without Yjs or a planner.

## Live trial: two writers, one decision

Two fresh CLI calls ran concurrently with different fictional evidence. Claude
saw only the general guide (14 days). Codex saw only the signed Kite exception
(30 days). Each returned a number and a quotation, not an update to a shared
file. The host checked the quotation against its source and normalized each
finding to the same sentence structure. This deliberately tested Edda's
**different values** check, not detection of arbitrary paraphrases.

The host published one finding per replica and merged their updates into a
third, read-only reviewer replica. A fresh Claude Code session received the
question, the starting ID `draft.md` and the read-only MCP desk, not either
writer's transcript. It read the draft, both findings, `kite.md` and `guide.md`.
It correctly answered **30 days for Kite** (signed notice, revision 7) and
**14 days elsewhere** (general guide, revision 4). Both claims survived;
**the reader**, not Yjs or Edda, resolved the difference in scope.

This was one live handoff. The replicas exchanged updates in local memory,
not over a network. The models did not directly operate a Yjs client. Neither
inference savings nor superiority over independent Markdown files was tested.

## What failed when we shared one field?

Starting from `Keep 7 days.`, two offline writers each replaced the digit with
`14` or `30`. Replicas converged, but the result was not an acceptable policy.

| Method | Observed result |
| --- | --- |
| Blind full-document Markdown replacement | One of two contributions lost |
| Revision check and rebase of independent appends | Both kept, one retry |
| Concurrent `Y.Text` digit replacement | `Keep 1430 days.` or `Keep 3014 days.` |
| Concurrent `Y.Map` writes to the same key | Only one visible value |
| Independent finding IDs plus a shared draft index | Both findings discoverable, disagreement flagged |

The Markdown comparison is a small stale-write simulation. Separate files per
finding also avoid that collision without a CRDT. Prefer those on a single
host unless offline replication or concurrent draft editing is needed.

## How the prototype works

- [replica.mjs](replica.mjs) keeps shared findings in `Y.Map` under unique IDs.
  One Yjs transaction also adds a link in `Y.Text`. Edda indexes the links and
  source records. Alerts queue only remote IDs for watched topics. They do not
  start a model call or put a document into the active context.
- Private notes and original source bodies never enter the Y.Doc automatically.
  The host must authorize the snapshot for each reader. Publication is deliberate;
  it can still disclose whatever the writer puts in the statement. Topic watches
  are **not access controls**. Use one authorization group per document.
- This adapter accepts only updates from trusted trial replicas. It is not safe
  to expose raw updates to arbitrary clients. There is no durable storage,
  approval mechanism, revocation protocol or automatic promotion to policy.
- [trial.mjs](trial.mjs) checks concurrent writes, reversed and duplicate delivery,
  offline catch-up, a late reader, private-note isolation, selective notices,
  search, citations and impact. Encoded byte counts are transport measurements,
  not token usage. [handoff.mjs](handoff.mjs) checks the two sourced claims with
  fixed inputs by default. Only its explicit live mode asks a model to judge.

## Reproduce

Use Node 22 and a trusted Edda development tree with `tools/verification/workspace.js`.
Manager's pinned verification revision does not yet include that API.
From the Manager root, with Edda checked out alongside Manager:

```sh
cd knowledge/experiments/collaboration
npm ci --ignore-scripts --no-audit --no-fund
npm test
```

For another Edda location, run `node trial.mjs /path/to/edda` and
`node handoff.mjs /path/to/edda`. After dependency installation these tests
are offline, with no Docker daemon, credentials or model calls.

**Optional live test:** `node handoff.mjs /path/to/edda --live` invokes two
Claude Code sessions and one Codex session with the installed CLIs and active
accounts. This can spend quota. It uses synthetic inputs and a disposable
working directory, disables session persistence and gives only the reviewer
the read-only desk. Check its answer and citations manually; an exit code
alone does not establish a correct conclusion.
