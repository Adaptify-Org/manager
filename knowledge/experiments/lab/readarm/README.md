# Do we need a dedicated write tool?

19 December 2026 · [Frozen plan](plan.md) · [Schemas and cases](trial.mjs) · [Records](records/) · [Offline scorer](../cases/readarm.mjs)

**On these editing tasks, no evidence for adding read alone.** All six
sessions offered it used Bash exclusively. With no guarded write, `cat`,
`grep`, `sed` and verification could share a shell call. This is observed
behavior, not a finding about the Actors' motives. It says nothing about
Actors with no shell or tasks focused on reading rather than editing.

| Six tasks per arm | A · Bash | R · Bash + read | Earlier compact pair + Bash |
|---|---:|---:|---:|
| Correct final state | 6/6 | 6/6 | 6/6 |
| Intervening saves kept | 3/3 | 3/3 | 3/3 |
| Sessions using read | unavailable | 0/6 | 6/6 |
| Related paths returned by read | — | 0 | 3 |
| Relevant note prose reached Actor, including shell | 2/3 | 1/3 | 1/3 |
| Tool calls | 17 | 14 | 26 |
| Mean first input incl. cache | 1,192.2 | 1,372.5 | 1,604.2 |
| Output tokens | 3,885 | 3,141 | 3,894 |
| Total reported tokens incl. cache | 40,011 | 36,321 | 68,952 |
| CLI estimate | $0.1399574 | $0.1299722 | $0.1676296 |

The [compact pair](../views/README.md) is a historical comparison, not a
fresh randomized arm. It required a guarded read for updates through write;
its high read adoption is not independent evidence of demand for read.
The stand-alone read raised first input by about 180 tokens. Fewer total
calls and lower estimated usage in R cannot be credited to executing a tool
that no Actor called. No difference in durable cleanup: the bad slow-retry
comment and stale UI document were reported but left as found.

## What the shell did and did not protect

[Delay changed](records/race-R.json) and [two changes](records/several-R.json):
the replacement touched only the delivery batch prefix, so later settings
survived. [Changed target](records/target-R.json): the substitution required
the old 24 and matched nothing after 40 landed. Both fresh arms checked and
reported the observed changes. Shell exit zero by itself was **not** evidence
that a substitution occurred. No pre-save conflict notification or atomicity
against a writer racing the shell command; the intervention was between calls.
The [blind overwrite control](../objects/README.md) still loses an update.

## Scope

Twelve new Claude CLI 2.1.328 Opus 5.5 sessions, same prompt, project grants
and Docker isolation as [views](../views/README.md), no network in the shell,
no host mounts. Only model-facing difference: one tool. [Transport changes](transport.patch)
relative to the handles desk; temporary launcher resolved imports from the checkout.
$0.2699296 combined CLI estimate for new sessions, not actual billing. One run
per cell. No production change. `./lab readarm` validates exposure, grants,
archived file deltas and final state without running recorded commands or models.
