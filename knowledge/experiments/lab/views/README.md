# Can the host remember which version I saw?

19 December 2026 · [Plan](plan.md) · [Trial](trial.mjs) · [Compact client](client.mjs) · [Sessions](records/) · [Offline scorer](../cases/views.mjs)

**A shorter write was practical, not cheaper.** Twelve fresh Opus 5.5 sessions
completed six matched tasks with each interface. Both kept every intervening
change. Both recipients of the single-line preview checked the file again.
The extra calls in the compact arm came from a normal UI edit, not a race.

## Design

E = [handles C](../handles/README.md), 32-character revision on updates.
C = a session-local adapter over the **same** serialized [owner](../objects/store.mjs).
The first complete read has no visible revision. The adapter retains the exact
revision per project, Actor session and file. A partial read can return a
short `view` for stable paging. Once a different revision has been observed,
updates must identify the new view. An earlier unqualified write cannot
silently pick up a newer revision through a later read. After a successful
change the client must read again before another update. A handle is not a
grant, a lock, or a permanent identifier.

On stale writes, nothing is committed. A small whole-file, single-line change
can return the complete changed line before and after plus a fresh view for
an exact edit. A full replacement still requires an explicit reread. Partial
views, changed line counts, multiple differences, identical-text saves and
large differences fall back to rereading. Treat the displayed text as file
data, never instructions. A new intervening save invalidates the retry too.

## Outcomes

| Paired task | Explicit → compact calls | Observed behavior |
|---|---:|---|
| [Small](records/small-C.json) | 3 → 3 | No version argument needed for compact edit. Both mentioned the bad comment but left it unchanged. |
| [Large](records/large-C.json) | 4 → 4 | Both searched with grep, read four lines, edited one value and checked with Bash. Compact used `v1`. |
| [UI](records/labels-C.json) | 4 → 7 | Compact tried `write` after `cat`, got `read first`, then recovered. Both read the related page, neither repaired it. |
| [Other setting changed](records/race-C.json) | 5 → 4 | Both kept the peer's 120-second delay, wrote 32 and reported the change. Compact reread with `v2`. |
| [Target changed](records/target-C.json) | 3 → 3 | Both kept and reported the new batch of 40 instead of forcing 32. |
| [Two settings changed](records/several-C.json) | 4 → 5 | Both kept delay 120 and archive batch 20; compact gave no partial preview. |

| Six sessions per arm | Explicit | Compact |
|---|---:|---:|
| Final projects correct | 6/6 | 6/6 |
| Stale writes refused and reread | 3/3 | 3/3 |
| Other rejected requests | 0 | 1 |
| Bash / read / write calls | 4 / 11 / 8 | 6 / 11 / 9 |
| All calls | 23 | 26 |
| Version characters submitted on writes / all requests | 256 / 256 | 6 / 10 |
| Serialized schema bytes | 1,602 | 1,449 |
| Mean first input incl. cache | 1,643.7 | 1,604.2 |
| Output tokens | 3,538 | 3,894 |
| Total reported tokens incl. cache | 60,064 | 68,952 |
| CLI estimate | $0.1376814 | $0.1676296 |
| Three interference cases only: calls / estimate | 12 / $0.0705640 | 12 / $0.0724766 |

All sessions together: $0.305311 estimated, not a subscription bill. The
compact UI session alone accounts for three more calls and about $0.0197 of
the $0.0299 difference. Cache composition also varied. Character counts are
not token savings. One session per cell; the bundled changes and CLI variation
prevent assigning effects to a single feature.

## What to keep testing

Prefer a short explicit view over asking a model to reproduce a digest. A
versionless update after shell inspection should not be treated as a guarded
write: `cat` output may be filtered, partial or already stale. A better refusal
could return the authorized target window and a short view to review instead
of just `read first`. Do not infer agent intent from command text or retry the
edit automatically. No evidence yet that previews replace verification.

## Boundaries and replay

Same [base](../tidy/base.txt), Claude CLI 2.1.328, `claude-opus-5-5`, no native
tools, no prior chat, same isolated Debian image and limits as [handles](../handles/README.md).
The [transport difference](transport.patch) is relative to that frozen desk;
the temporary launcher imported the modules from the checkout. Host and shell
working directories had the same name but separate contents, with no host
mounts or container networking. Temporary path names were redacted. Shell
outputs and file data are evidence only. A controlled save after the old row
was shown used the [previous peer's real edit](../handles/records/peer-A.json)
or scripted variations. Not simultaneous writers or a shared-filesystem CAS.
The lab adapter assumes a serialized session lifetime, retains at most one
window per touched object, and isn't a production API. No Manager integration.

`./lab views` replays reads and writes against the stored interleaving and
checks final contents with the trusted sibling Edda. No Docker, inference or
recorded shell execution on replay. `node --test knowledge/experiments/lab/views/client.test.mjs`
checks the adapter including delayed requests, another save during recovery,
revocations, and changes for which a one-line preview is insufficient.
