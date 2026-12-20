# Read the Lazy Swarm branch through Edda

From the Manager root, using Node 22.18+ and a **trusted** Edda development
checkout at `../edda` (or `EDDA_DIR`) exporting `tools/verification/workspace.js`:

```sh
go run ./knowledge/experiments/edda-actors 'changing focus'
EDDA_DESK_TEST=1 go test -race -count=1 ./knowledge/experiments/edda-actors
go test -count=1 ./internal/board -run 'TestViewFocus|TestFocusedBoardResponse'
```

The development API is not shipped in Manager's pinned Edda commit. This
experiment adds no runtime dependency to Manager. Use non-sensitive search
terms: the question is a command argument. The Node permission flags limit
filesystem access but are not a sandbox for untrusted code.

A temporary Manager `reader` sends two concurrent requests through
`runtime.AttachPartner` and `manager.send`. The `map` Actor follows explicit
links from the design, marks repeat visits with ↩, and separately ranks search
leads. `evidence` follows incoming links from the recorded Board experiment
and matches filenames in findings to supplied source references. Revision
labels are twelve hex digits of the current content SHA-256, not the revision
seen by the original authors. The third command above tests the current code.

Both responders are deterministic Edda clients, not LLMs. They receive the
same eight project records listed in `main.go`, not chats, provider keys or
live registries. No link opens another file. No worker survives the command.
This tests delegated lookup, not autonomous collaboration or live TUI state.

## Can we recover connections without links?

Run on macOS with `swiftc` and Apple's local English sentence embeddings:

```sh
go run ./knowledge/experiments/edda-actors --blind > /tmp/edda-ranking.json
EDDA_DESK_TEST=1 EDDA_BLIND_TEST=1 go test -count=1 -race ./knowledge/experiments/edda-actors
```

The report includes the corpus digest, per-case candidates and aggregate counts.
For this run, 16 records in `blind.go` had SHA-256 digest
`1b1227ce6cced0a0d3853bc4a0db88188c96866e697addb7148d99d9d8028f6a`.
The two runs were byte-identical (macOS arm64, Node 22.22.2, Swift 6.4.2).
The unpinned development workspace and local system model can vary between machines.

| Method | Hidden citations in first 3 | Intended source first | Intended source in first 3 | Unrelated prompts with suggestions |
| --- | ---: | ---: | ---: | ---: |
| Edda `find` | 6/10 | 4/12 | 7/12 | 4/4 |
| Local sentence vectors | 2/10 | 5/12 | 8/12 | 4/4 |
| Sum of reciprocal ranks | 5/10 | 7/12 | 8/12 | 4/4 |
| Only matching first choices | 0/10 | 2/12 | 2/12 | 1/4 |

`blind.mjs` extracts directed links from the originals and holds back the key.
For ranking, it removes inline Markdown links including labels, code, table rows
and URLs, then keeps up to 320 characters of each paragraph over 30 characters.
Both Actors receive the same anonymous passages and queries. `rank.mjs` runs
Edda on explicit empty reference sets; `embed.swift` uses each document's best
paragraph cosine. For the six sources with in-corpus links we search with the
first two retained passages (400 characters total) and exclude the source
itself before scoring. The separate 12 questions have one preselected target
each. Four unrelated questions probe whether the methods abstain. There is no
confidence threshold. The agreement method returns at most one result.

This small, hand-selected set tests retrieval, not general knowledge discovery.
A citation can concern something missing from the introduction. Uncited
results are not automatically errors, and a document can answer a question
without being its designated target. Even both methods agreeing can mislead:
they selected Lazy Swarm for a contested **insurance claim**. The question
about changing conversational topics ranked Lazy Swarm second in each method
and third after combining them.

### Two uncited leads checked against the originals

- The vector Actor's first result for [Lazy Swarm](../../decisions/lazy-swarm.md)
  was the [handoff trial](../working-context/README.md). The design asks whether
  another team can resume an investigation without replaying the chat. A fresh
  reader actually corrected a stale 14-day retention note to 30 days by checking
  revision 2. That supports the evidence-recovery part, not continuous execution.
- Its third result was the [partner-intent trial](../partner-intent/README.md).
  The design distinguishes changing attention from authorizing a worker. In the
  trial a partner edited after agreement with a diagnosis. This is a related
  failure of consent interpretation, not a demonstration of worker activation.

The Actors ranked documents; a separate reading supplied these interpretations.
No inferred relationship was written back to those sources. Treat candidates
as leads to inspect, not established Board branches.

For the separate local `--contribute` trial, see the [private contribution
interface](../../understanding/README.md#optional-actor-contributions). It uses
two table checks, not a model or an automatic change to an interpretation.

## Can I find an Actor's interest from the file I'm working on?

From the Manager root, try the ordinary Edda client first (trusted sibling
`edda-public` checkout, tested at `5603ee8`):

```sh
node ../edda-public/bin/edda.mjs context internal/driver/native.go
node ../edda-public/bin/edda.mjs context knowledge/experiments/goldfish/bash-context-opus-preflight.md
EDDA_DESK_TEST=1 EDDA_DIR="$PWD/../edda-public" go test -v -count=1 -run '^TestSharedInterests$' ./knowledge/experiments/edda-actors
```

The [Steward's working note](../../actors/steward.md) is ordinary Markdown.
It changed after a real [preflight](../goldfish/bash-context-opus-preflight.md)
recorded the same authentication contrast as the Steward's [local checks](../goldfish/claude-profile-observation.md).
We don't know if either writer read the other's findings before checking.
An indirect link via the experiment was insufficient for the normal driver
lookup: Edda's default task search excludes experiment archives. Direct links
in the working note surfaced it from both command builders. Ranked search
also surfaced the note for `internal/direct/history_test.go`, an unrelated
file. A ranked result isn't evidence that someone cares about that file.

`TestSharedInterests` uses two temporary list-only Manager registrations,
no `send` or reply endpoints. The test harness runs deterministic Node readers
on their behalf. Each gets the same six allowlisted records, or five with the
Steward note removed. Neither receives the author's name as a query. Edda
`impact` follows incoming links, not word matches. The test checks the actual
note and SHA-256, not just a matching title.

| Scripted starting point | Note withheld | Note shared |
|---|---:|---:|
| Driver: native and direct Claude code | 0/2 | 2/2 |
| Review: preflight | 0/1 | 1/1 |
| Both readers: same unrelated history test | 0/2 | 0/2 |

This is a wiring check on hand-linked evidence, not an estimate of relevance
or proof that another reasoning model noticed or acted. No background watch,
provider call or checkout synchronization. Run from a checkout containing
the listed files; an untracked note won't follow a Git clone. A link is data,
not permission to open a target or spend quota.
