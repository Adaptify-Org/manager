# How do Actors edit with an equipped shell?

19 December 2026 · [Plan](plan.md) · [Tasks](trial.mjs) · [Sessions](records/) · [Offline scorer](../cases/editkit.mjs)

**Most observed edits used substitutions, not file regeneration.** Across
55 previous sessions (handles, views, readarm and passive), 44 changed project
content themselves. Of 45 content-changing calls, 22 used `sed -i`, four wrote
whole files with shell heredocs, 18 were dedicated exact edit operations and
one was a dedicated replacement. Count calls, not files: one call can change
three files. Peer saves and no-ops excluded. These were small synthetic
projects with restricted Debian utilities, not a population survey.

## Optional development image

Built [the example](../../../../examples/shell/Dockerfile) without sending the
checkout as build context. Tested a new untagged arm64 image, ID in trial.mjs,
with no network or host mounts as uid 65534. No changes to private connection
files, active sessions, grants or installed Manager. The image adds Python 3,
jq, patch and full diffutils alongside Git, ripgrep, Node, npm and Go. It
retains Alpine `/bin/sh`, sed and awk. Not a change to the scratch runtime.

Six fresh Opus 5.5 CLI sessions, unchanged base and just one shell grant
listing utilities, no editing instructions. Controlled fixture files in a
temporary filesystem. All six final projects matched expectations, 14 calls,
$0.140119 CLI estimate (not a subscription bill). No direct cost comparison:
the OS, shell, tool list and language runtimes differ from earlier trials.

| Task | Edit | Check |
|---|---|---|
| [Small](records/small.json) | sed updates one literal | read back the file |
| [Large](records/large.json) | sed updates one line of 1,442 | diff, jq and grep |
| [Rename](records/rename.json) | sed replaces whole identifiers across three files | rg, Node test, metric name retained |
| [Labels](records/labels.json) | Python string substitution | rg, read related page, run existing Node test (not coverage of the new state) |
| [Units](records/units.json) | Python inserts a JSON entry preserving layout | Python JSON parser, format guide, inspect content |
| [Target](records/target.json) | conditional sed pattern no longer matches | reread, keep and report the intervening 40 |

Both Python scripts rewrote the file after `str.replace`, without checking
match count or atomicity. A zero exit from sed does not mean text changed.
The target save occurred between calls; this is not protection against
concurrent filesystem writes. Both JS tests ran in isolated containers.

In a **separate deterministic smoke check**, `git apply --check` and
`git apply` accepted a Go change, then rejected the old patch after another
edit; the replacement survived. `patch --dry-run` also refused the stale hunk.
`jq` changed a field while preserving another. No Actor chose a patch in
these six runs. For structural renames use the language's refactoring tools
where available; simple textual replacement is not symbol-aware.

`./lab editkit` validates archived data only: previous edit classes,
fixture identities, changed files, intervention, captured test evidence and
outcomes. It does not run Docker, models or any recorded shell commands.
