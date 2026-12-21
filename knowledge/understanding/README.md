# Lazy Swarm evidence notebook

From the Manager root, use Node 22.18+ and a trusted Edda checkout. The default
is `../edda-public` (tested at `5603ee89b32165c3274ade7dbe5419d70045300a`).
Set `EDDA_DIR` for another checkout with `tools/verification/workspace.js`.
The older Makefile pin does not ship that API. No change to the Manager build,
model prompts, live registry or Edda is required.

```sh
mkdir -p bin
(umask 077; node knowledge/understanding/run.mjs html > bin/understanding.html)
open bin/understanding.html  # macOS; otherwise open the file in a browser
node knowledge/understanding/run.mjs tree continuity
node knowledge/understanding/run.mjs find 'agreement with a diagnosis'
node knowledge/understanding/run.mjs impact experiments/working-context/README.md
node knowledge/understanding/run.mjs json
node --test knowledge/understanding/layer.test.mjs
```

This is a local, read-only view of **authored interpretations**, not a history
of live activity. Expand a source to inspect its quoted lines. Follow “Also
cited by” to inspect another question using that source. Shared citations do
not mean shared conclusions. HTML and JSON include quotes: keep them within
the same access boundary. Regenerate after edits; old exports do not refresh.

## Boundary

- `layer.mjs` accepts a workspace constructor, authorized notes and a map of
  authorized source texts. Edda provides the disposable index, reference reads,
  search and reverse impact. No links are opened. Search returns leads only.
- `notes.json` is the durable part of this prototype. The layer owns the
  distinction between design, observation, counterexample and limit. These
  labels and the author's name are supplied by the writer, not verified by
  Edda. An Actor does not need to write a note or adopt this format to work.
- `run.mjs` supplies seven allowlisted, local research documents in one trusted
  checkout. It never reads chat transcripts, private cards or arbitrary paths
  supplied by a note. This is not a multi-user access-control system. A host
  must filter **both** notes and sources before constructing each projection.
- Each citation pins a full-file SHA-256 and one-based inclusive line range.
  A changed or unavailable source marks dependent interpretations for review
  and withholds the quote. Even unrelated edits can trigger review. A match
  only confirms the source version, not the interpretation. No historical
  source archive or automatic revision approval is implied.

To revise an interpretation, inspect the source and its limits, update the
note and the cited lines, then pin the reviewed file's `shasum -a 256` in the
citation. Do not refresh hashes automatically. New source material requires an
explicit host allowlist change. The tests exercise drift and withdrawal in
memory without editing the research files.

## Optional Actor contributions

Use one dedicated, owner-only directory with a trusted parent per project and
access boundary. Requires Edda's `inbox.js` as well as `workspace.js`. Edda's
inboxes are plaintext, local, single-writer storage. Keep review exports private.

```sh
export NOTEBOOK_HOME="$HOME/.local/share/manager-swarm-notebook"
go run ./knowledge/experiments/edda-actors --contribute
node knowledge/understanding/run.mjs review
(umask 077; node knowledge/understanding/run.mjs private-html > "$NOTEBOOK_HOME/review.html")
open "$NOTEBOOK_HOME/review.html"
```

This explicit local trial uses two rule-based Manager Actors, not LLMs. The
reader passes one authorized question and its referenced project documents to
both, without chat history, other proposals or inbox access. `contrast` checks
recorded submissions against the claim about motivation; `order` compares who
submitted the shared edit and the two final tables. Either can return `null`.
The reader assigns labels from its actual message routes and serializes writes.
The prose templates are authored, not spontaneous discoveries.

Any trusted host can adapt an Actor's free-form reply. `packet ownership` (or
another question ID) returns the question, `base` revision and documents. Pass
one JSON object on stdin to `node knowledge/understanding/run.mjs submit LABEL`:

```json
{
  "id": "ownership", "base": "<packet base>", "kind": "challenge",
  "text": "The table measures submissions, not motives.",
  "evidence": [{"source":"experiments/collaboration/awareness.md",
                "revision":"<document revision>","from":23,"to":28}]
}
```

`kind` is `support`, `challenge` or `refine`. Cite 1–4 exact ranges within the
branch's documents. Optional `replyTo` is the full key of a privately kept
response on that same question. `review` returns full keys and checked passages.
After inspecting a response, `keep FULL_KEY` preserves it in the private kept
collection. This is not publication or endorsement. A reply is a separate item,
not an edit to the source. Changed questions or missing/changed evidence block
new submissions and keeps. Repeating the same submission is idempotent. Local
labels are attribution, not proof of identity. Never expose the operator CLI,
private inbox or review export to untrusted clients. Do not mix projects.

Ordinary `html`, `tree`, `find`, `json` and `packet` do not load either inbox.
Nothing automatically edits notes, grants permissions, spends money or sends
contributions to other Actors. To verify both the private and ordinary paths:

```sh
node --test knowledge/understanding/*.test.mjs
EDDA_DESK_TEST=1 EDDA_DIR=../edda-public go test -race -count=1 ./knowledge/experiments/edda-actors
```
