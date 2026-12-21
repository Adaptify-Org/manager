# Can an ordinary Bash result surface a useful note?

19 December 2026 · [Plan](plan.md) · [Tasks](trial.mjs) · [Decorator](hints.mjs) · [Records](records/) · [Offline scorer](../cases/passive.mjs)

**A separate hint worked mechanically; no additional evidence reached these
readers.** Twelve fresh Opus 5.5 CLI sessions, six pairs. Both arms had only
Bash, the same base prompt and identical tool description naming `rg`. Both
solved all six tasks and received the same four out of five linked notes in
command output. Three notes appeared after a hint, but controls also found them.
No automatic activation or production integration.

| Observation | A: Bash | H: Bash with optional related path |
|---|---:|---:|
| Sessions invoking ripgrep | 3/6 | 2/6 |
| Tool calls | 13 | 14 |
| Hints | 0 | 4 |
| Relevant prose shown | 4/5 | 4/5 |
| Correct final state and answer | 6/6 | 6/6 |
| Reported tokens including cache categories | 32,485 | 35,448 |
| CLI estimate | $0.1317468 | $0.1375550 |

- [Small](records/small-H.json): no retry note opened. Both pointed out the
  one-minute vs two-minute mismatch, neither changed it.
- [Labels](records/labels-H.json): after the pointer, a wildcard `cat` returned
  the note. Both reported `Queued` versus `Waiting`, neither repaired the page.
  H tried a sed form that did not make the edit, masked by the compound command;
  it verified and recovered. Zero final nonzero exits do not mean every
  subcommand succeeded.
- [Clock](records/clock-H.json) and [stale](records/stale-H.json): `ls -R` already
  showed the filenames. Both pairs read the notes, explained the 30+15 second
  grace period, or correctly favored the >=8 check and test over stale prose.
- [Units](records/units-H.json): `rg` returned the storage rule in the same
  result; the decorator was silent. Both added the 90-second interval as 18 ticks.
- [Control](records/control-H.json): no unrelated hint. Both distinguished
  empty text from null and correctly described the fallback.

## Mechanism and limits

The model sees the same `output` and `exit` plus, when matched, a sibling
`environment.related` path. No alias, wrapper, injection into stdout or stderr,
additional tool, new base instruction, or automatic reading of the suggested
page by the Actor. The host builds an Edda index from a small pre-authorized
snapshot, matching distinctive result lines to unique objects. A match is a
lead, not provenance or permission: arbitrary text can resemble code. One
path per result, at most once per page; skip failed/capped output, denied or
changed evidence and recognized note bodies. This design does not establish
scalability or suitability for general workspaces. Test more realistic, less
obvious relationships before adding context to production tool results.

[Transport changes](transport.patch) relative to handles; temporary launcher
resolved module imports in this checkout. Same isolated no-network Docker
setup as views, a Debian ripgrep 13.0.0 binary in container tmpfs, no host
mounts. CLI 2.1.328. Temporary paths redacted. Manual inspection of answers
supplements mechanical markers. Estimates are not subscription billing.
One observation per task and condition, not an efficacy estimate.

`./lab passive` checks archived results and reruns the decorator without
executing model commands or invoking inference. Use `node --test knowledge/experiments/lab/passive/hints.test.mjs`
from the root for shell invariants and permission checks with trusted Edda.
