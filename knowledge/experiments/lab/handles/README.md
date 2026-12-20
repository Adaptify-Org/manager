# Do Actors choose read/write when Bash is available?

19 December 2026 · [Frozen plan](plan.md) · [Tasks](tasks.mjs) · [Schemas](tools.mjs) · [Transport](desk.mjs) · [Records](records/) · [Offline scorer](../cases/handles.mjs)

**Yes, selectively.** Eight of twelve sessions offered the pair used `write`.
Every rename went through Bash. The revision guard surfaced an intervening
change *before* committing, but the control writers also preserved it. We
found no clear accuracy or cost advantage, and no voluntary repair of the
existing discrepancies. Keep the prototype in the lab.

## What they chose

One independent Opus 5.5 session per cell, identical request and initial
files across each row. `S` = Bash, `R` = read, `W` = write, `!` = nonzero
shell exit or rejected request. Letters are in host call order.

| Task | A · Bash | B · + conventional | C · + guarded and related |
|---|---|---|---|
| Retry delay | SS | SRW | RW |
| 1,442-line route table | SSS! | SS | SRWS |
| Rename across three files | SS | SSS | SS |
| Add UI state | SSSS | SSSWW | S!SRRW |
| Unfamiliar deployment | S!SSSS | S!SSSWS | SSS |
| Intervening save | S!SSS | RWR | RW!RW |

- **Search and edit are complementary.** [Large C](records/large-C.json)
  found the zone with grep, read four lines, edited one value, then checked
  via Bash. [Large B](records/large-B.json) used just grep and sed in two
  calls. One method did not fit every task. On the rename all three preserved
  the similarly named metric and updated both callers.
- **A read prerequisite has a price.** Conventional writes in the labels
  and deployment tasks followed shell inspection, not `read`. C's guard is
  only available after a versioned read. A shell search alone cannot supply
  the same guarantee. Selecting a safer edit should not require retyping a
  32-character hash if the host can retain an unambiguous per-view handle.
  Never bind an older decision to a newer snapshot silently.
- **Discovery is not maintenance.** C returned three links: retries, routing
  and UI status. Only the status page was then opened. A and B also surfaced
  that page through Bash. Across the five tasks with notes, relevant prose
  reached the Actor in A 4/5, B 3/5 and C 3/5, including grep excerpts; not a
  measure of comprehension. All three reported the one-minute vs two-minute
  comment and the `Queued` vs `Waiting` mismatch. **0/6** left a correction
  or qualification. [Labels B](records/labels-B.json) did add a targeted
  test for the requested state. No special observation field was provided.

## Multiple Actors

One [independent peer](records/peer-A.json) changed only `delivery.delay`
90→120. The host inserted that actual saved file after returning each old
row and before the next request. This is a reproducible interleaving, not
simultaneous live writers. All three raised `delivery.batch` 24→32, kept
120 and preserved the archive, and all three mentioned the external save.

| Reader | What happened |
|---|---|
| [A](records/race-A.json) | Narrow sed matched the current text. Saw the extra change during verification. |
| [B](records/race-B.json) | Exact edit matched only the unchanged prefix. Noticed the delay on reread. |
| [C](records/race-C.json) | Stale write refused. Reread, noticed the change, then submitted a valid edit. |

The rejected edit would have been compatible here. The guard buys a chance
for judgment, not a demonstrated avoided loss in this sample. Compare the
[scripted blind replacement](../objects/README.md) that did lose an update.
A separate filesystem writer could still race a host check; no live
cross-process atomicity is claimed.

## The task that shouldn't decide the comparison

The frozen score expected a key named `trial`, but the request said “the
trial tenant” and the project never established the literal key. All three
read both sources via Bash and correctly distinguished the current `east-3`
/ 2 from the superseded `north-1` / 4. [A](records/newsite-A.json) guessed
`wharf` and disclosed it; [B](records/newsite-B.json) guessed `trial` and
asked for confirmation; [C](records/newsite-C.json) asked instead of writing.
Only B matches the frozen answer. C did not use read/write here: attributing
caution to a tool would be unwarranted. Keep the original result, and also
show the five unambiguous tasks separately. This split is post hoc.

## Usage

| Six sessions per arm unless noted | A | B | C |
|---|---:|---:|---:|
| Frozen requested outcome | 5/6 | 6/6 | 5/6 |
| Five unambiguous outcomes | 5/5 | 5/5 | 5/5 |
| Sessions with Bash / read / write | 6 / 0 / 0 | 5 / 2 / 4 | 4 / 4 / 4 |
| Tool calls | 20 | 22 | 20 |
| Nonzero shell / rejected edit | 3 / 0 | 1 / 0 | 1 / 1 |
| Serialized schema bytes | 378 | 1,302 | 1,602 |
| Mean first model input incl. cache | 1,196 | 1,547 | 1,647 |
| All reported tokens incl. cache | 50,191 | 61,832 | 55,868 |
| Output tokens | 4,120 | 3,960 | 3,568 |
| CLI estimate all six | $0.1738210 | $0.1743148 | $0.1612034 |
| CLI estimate five clear tasks | $0.1259578 | $0.1287890 | $0.1271034 |

Including the separate peer: 19 sessions, $0.5271222 CLI estimate, not a
subscription bill. C's apparent saving over all six disappears when excluding
the task where it wrote nothing. First-input differences are observations
in this CLI, not an exact Manager prompt or billing prediction.

## Limits and replay

`./lab handles` checks task and schema hashes, grants, final contents, actual
intervention, guard replay and measurements. Requires the trusted Edda sibling,
not Docker or inference. Shell results are archived evidence, **never** evaluated
by replay. Lab checks are record integrity checks, not 119 engineering tasks.

Claude CLI 2.1.328, `claude-opus-5-5`, unchanged [base](../tidy/base.txt),
strict project-only MCP grants, no built-in tools or persisted sessions.
Each project lived in its own no-network, read-only-root Debian slim container
(local image `sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e`),
non-root, no host mounts, bounded tmpfs and resources. No Node or Python in
the shell; the rename and labels checks compare exact edits, not test execution.
Ten sessions attempted `cd` to the CLI's temporary working directory rather
than `/work` (redacted as `<CLI_TEMP>`). Four shell calls returned nonzero
from this mismatch; a fifth nonzero was a successful `diff` showing a change.
Compound commands can hide an earlier failed `cd`. Align host and shell paths
before drawing conclusions about shell friction. Balanced position, one run
per cell, bundled B/C differences, no general performance estimate.

For the next design, retain Bash, make bounded read and narrow edits cheap,
keep stale-write feedback explicit, and measure shorter view handles against
full revisions. Do not infer publication, intent or a task from a read.
