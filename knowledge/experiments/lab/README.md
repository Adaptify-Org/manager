# Manager lab

A small local runner for trusted experiments. [Morning report: 10 studies](morning/README.md). [First Steward report](report.md) · [working interests](../../actors/steward.md).

## Signals without a workflow

A signal can be one sentence. No category, task, rating or proposed solution is
required. Record what happened; add a pointer if useful. A proposed explanation
is still a suggestion, whoever proposed it.

```sh
./lab signal 'The tree omitted the work that built it. It took a reminder to add it.'
./lab signal              # read the notes from this checkout
./lab view                # latest local note and saved comparisons; no new run
```

The first command appends one line to `bin/lab/signals.md` (local, editable,
ignored by Git). The interactive view shows a short preview. `view --once`,
piped views, reports and experiment records omit it. No chats or other
workspaces are searched. As with all shell commands, avoid secrets. Removing
`bin/lab` removes the notes and run history. The plural `./lab signals` is
an older inbox experiment; `./lab observe` edits a **project-visible** page.

### Which changes are worth keeping?

Run these individually to populate the first screen. They rescore archived
records offline; rerunning does not increase the sample size. PASS checks the
replay, not the hypothesis. Use `./lab history NAME` to locate source hashes
and the exact local result. Check that the input and scoring rule match before
interpreting a difference.

| Question | Evidence and limits |
| --- | --- |
| Did more hints improve repairs? `./lab signal-quality` | [Two detector trials](failure/README.md): the first tool result carried a hint on 0/3 vs 3/3 independently failing inputs. Both sets of requested repairs passed 2/2 package tests. Unknown intent called for no edit. One green control each. |
| Was a second opinion worth it? `./lab review` | [Queue verdicts](../goldfish/README.md): 2/2 in both conditions; estimated pair costs $0.021654 solo and $0.050589 with required review. [Board exercise](morning/README.md): 7/8 vs 8/8 with corrections. Separate studies, not a rule to always or never review. |
| Did continuing a chat save money? `./lab recurrence` | [Three tasks, three rounds](recurrence/README.md): both 9/9. Continued used more tokens including cache but had a slightly lower CLI estimate. One lineage per task; not proof of savings. |

[External replay](../collaboration/agensh.md): 140,986 of 144,290 successful
posts were direct. These are posts, not reads, avoided turns or improved
results. Use this to suggest a comparison, not as evidence of Manager's
performance.

In the [hint scorer](cases/signal-quality.mjs), timely coverage divides unique
first-return hits by **all** independently failing inputs, including silent
misses. Hits per hint divides the same numerator by **all** hints, including
repeats and false alarms; no hints means unknown, not zero precision. These
measure delivery, not attention. No denominator is inferred from free text.

For an economic comparison use all attempts, including failed ones, divided
by independently verified successes. Keep prices unknown if parent, retry,
review or verification usage is missing. Cached reads inside reported input
are not additional tokens. A closed task alone is not a verified outcome.

## Run the Lab

From the Manager root, Node 22.22.2 tested. Edda cases use a trusted sibling
`../edda-public` (tested at `5603ee8`) or `EDDA_DIR` pointing to a checkout
with `tools/verification/workspace.js`. No package install, API key, daemon or
new model call. `attention` and a new starter don't require Edda.

```sh
./lab                    # controlled return, not a live checkpoint
./lab list               # discover cases without loading their code
./lab objects            # [read/write prototype](objects/README.md), scripted Bash controls
./lab handles            # offline: 19 Opus sessions, Bash vs two read/write designs
./lab views              # offline: 12 Opus sessions, compact vs explicit revisions
./lab readarm            # offline: Bash vs Bash plus read without dedicated write
./lab passive            # offline: Bash with rg, with or without related paths
./lab failure            # inbox + Bash callback Go overlays and archived failure leads
python3 -B knowledge/experiments/lab/shell-pairs/check.py  # RTK, native previews and long jobs
python3 -B knowledge/experiments/lab/five/check.py  # five incremental Bash trials
python3 -B knowledge/experiments/lab/filters/check.py  # open-source filters and Squeez test set
python3 -B knowledge/experiments/lab/jobs/check.py  # Bash vs CLI vs background-field discovery
python3 -B knowledge/experiments/lab/power/check.py  # stock tools in the development image
python3 -B knowledge/experiments/lab/app-shell/check.py  # Actor-built help-desk workspace
python3 -B knowledge/experiments/lab/app-sql/check.py  # current data behind an Actor-defined SQL view
./lab editkit            # offline: editing choices in the optional development image
./lab scripts            # offline: do Actors leave and reuse Bash helpers?
./lab recurrence         # offline: three visits with or without conversation continuity
./lab tidy               # offline prompt comparison: what was actually edited?
./lab marks              # offline: did a voluntary observation reach a new reader?
./lab find 'retry after acknowledgment'   # read-only question lookup
./lab find internal/board/board.go        # direct evidence links only
./lab verify             # current Board and inbox evidence, seven focused Go tests
./lab morning            # 10 studies, 20 archived Opus sessions, local Go keys
./lab now                # compare selected project evidence; save this visit
./lab discovery          # synthetic co-citation test
./lab attention          # rescore earlier replies, no new model calls
./lab reuse              # isolated Go probes on three committed Board versions
./lab conditions         # replay inbox inspections; local Go and Git history
./lab signals            # Edda to a disposable waiting Manager inbox
./lab encounter          # offline grading of two optional Edda searches
./lab follow             # recorded voluntary choice + local Git, Go, Python 3, Edda
./lab report             # latest saved outcomes, no execution or checkpoint change
./lab history now        # latest ten visits including failures
./lab return --json      # full result for automation
./lab new example        # once: write one starter, never overwrite
./lab example            # run it after editing cases/example.mjs
```

A case is a trusted JS module. Its first comment describes it. Export a
function receiving `{input, hash, check, metric, note, edda, previous}`. Use
`input('project/path')` for bounded text inputs, `await edda()` for the
workspace factory, `check(label, actual, expected)` for a deep comparison
(default expected `true`), and `metric(name, number)` for outcomes. Keep
observations separate from assertions: passing the experimental checks does
not imply a good outcome. Return a small JSON checkpoint if needed. No edits
to the runner or registry needed. Helpers imported by a case should also be
listed with `input()` to fingerprint them. This is not a sandbox: review new
code before running it. Do not put credentials, private messages or raw
provider output into notes, check values, exceptions or state.

**Records.** Each completed invocation writes one local JSON file under
`bin/lab/` (ignored by Git). The CLI compares against the last successful run
of that case. Checked failures and thrown errors exit 1 and are retained;
usage/setup errors exit 2. A killed process or storage failure may leave no
record. SHA-256 identifies the read inputs, not an atomic repository snapshot.
Timings in records exclude Node startup and final persistence. Use the same
checkout and run `now` serially: concurrent visits are not coordinated.
Removing local results loses that checkout's comparison history. Publish
findings separately here, not by sharing the raw results directory.

## Leave a doubt where it matters

If the evidence is clear and the change is yours to make, fix the code or
subject page directly. If something still seems wrong, an optional line on
that same page can help the next reader. Neither choice is mandatory.

```sh
./lab find internal/board/board.go
# Example only: this next command writes to the project page.
./lab observe knowledge/understanding/board-replay.md 'Does this apply when the subscriber changes workspaces?'
```

This appends `> Observation: …` to an existing **project-visible** page in
[the catalog](evidence.mjs). Only use it with write permission in a trusted
checkout and text safe for that project. No private chat, secrets, or
restricted references. It doesn't record the author, copy the conversation,
edit source, commit files, send messages, start workers, or assign work.
Other checkouts see the change only when the page itself is shared.

Ordinary edits work too. The shortcut takes one short plain-text line, up to
320 characters. Identical lines are skipped on repeat; this isn't a lock
against concurrent editors. `./lab find` shows the latest observation per
returned page separately from check results. Other observations stay on the
page. A code revision or passing test doesn't resolve a question. Remove or
replace the line in a normal edit when the evidence warrants it. This is a
local lab convenience, not a new tool in every Actor's prompt.

## Steward maintenance

`./lab find` uses Edda on the four [selected project notes](evidence.mjs).
It shows up to two leads, the current status of the latest local `verify`
record for selected inputs, and a focused command. It does not record queries,
subscribe, run tests, inject context or create a checkpoint. Only `./lab verify`
refreshes that verification record; running one focused Go test does not.
A changed note, source, check or verifier is a review lead, not a verdict.
The comparison does not cover every dependency, toolchain or live condition.

A contributor can update a subject page in the same change as the behavior
and test. A `Related:` line with exact file paths makes the page a candidate
for Manager's existing scope map; no lab registration is needed for that.
Keep ordinary Markdown links for Edda. A map or search result is a lead, not
a request to write a note, run tests, send a message or spend model quota.

For a successor Steward: the [catalog](evidence.mjs) is the explicit list of
trusted pages, dependencies and test names. Add a mapping there when a new
page needs these checks; links alone cannot expand access. Correct the living
page when behavior changes, preserving contrary evidence and archived trials.
The commands are available on demand, not a scheduled maintenance loop.

When resuming stewardship in this checkout, I use `./lab report` for the
previous results and `./lab now` for the next comparison. I inspect changed
sources before revising my [working note](../../actors/steward.md). A signal
is a lead, not authorization or proof of a result. The host-selected filenames
in [now](cases/now.mjs) bound the view; Markdown links cannot add files. A
missing expected file on the initial visit is not a deletion. Changing the
selection can look like appearance or loss; check the input hashes before
interpreting it. This reads the small snapshot on each invocation, not the
entire repository, and captures net changes only. It never schedules a turn.

After runner changes, exercise a fresh temporary lab and check the existing
list-only Actor trial. From the Manager root:

```sh
node --test knowledge/experiments/lab/lab.test.mjs
EDDA_DESK_TEST=1 EDDA_DIR="$PWD/../edda-public" GOPROXY=off go test -race -count=1 ./knowledge/experiments/edda-actors
```

## View the workspace without running anything in the lab

**Native right panel.** In a Manager build containing the Lab tab, start
from this checkout and type `/lab` or click **Lab** beside **Agent** and
**Board**. At 80 columns or wider, Esc returns to chat and leaves Lab docked.
Use the mouse wheel or focus Lab and use j/k. `/split 55` gives chat 55% of
the available width; `/hide` closes the panel. Narrow windows show one pane
at a time. The tab choice is local to this session.

The panel reads recent `bin/lab` JSON summaries from the launch directory,
refreshing on the TUI's three-second timer. It shows up to 20 experiments
from the latest 200 matching files, bounded to 4 MiB total. It never runs
checkout scripts, submits a prompt, or changes the checkpoint. A missing
or unreadable latest record is not replaced by an older success.

**Standalone terminal view** (also works on older Manager builds):

In Manager press **Ctrl-]** or type `/terminal`, then run `./lab view` from
this checkout. The terminal pane can remain open alongside chat. `1`–`5`
select Environment, Actors, Board, Lab and Runs, Tab cycles, arrows or j/k
scroll, r refreshes, q exits. The screen refreshes every five seconds.
`./lab view --once` or piped output prints a plain snapshot and exits.
No browser, server, background Actor, model call or lab run. The optional
macOS `Manager Lab.command` launcher opens the same terminal interface.

Environment compares selected file hashes with the last successful `now`.
Actors shows published `knowledge/actors/NAME.md` files, not private sessions
or a list of running processes. Lab shows saved check outcomes and Runs lists
up to 50 recent results. No registration is needed for these sections.

Board is optional: `./lab view --board TEAM ACTOR PROJECT WORKSPACE` uses a
named team's existing grants and the passive Manager `BoardSnapshot` reader.
Use `shared` or a 64-character workspace ID. This builds a temporary local Go
helper with downloads disabled. No inbox replay, subscription or fallback to
another workspace. Without an explicit selection the Board stays unconnected.
