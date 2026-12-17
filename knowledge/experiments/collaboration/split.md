# When is a helper worth a separate turn?

Related: runtime/split.go

On a small scope-matching fix, **working alone was enough**. When offered
`split`, the parent chose not to call it. Requiring a helper produced more
regression cases but did not change the result of the independent checks.
For S1.21.3, the extra turn bought more regression cases, not a better score on this task.
Keep the [split tool opt-in](../../../README.md#let-a-native-runner-ask-for-a-contribution).

## Live pilot, 16 December 2026

Three sequential one-shot Freehand runs on fresh private copies of the same
synthetic Git commit. Both Actors used Claude Code with the Sonnet alias.
The local Codex profile requires a rule-loading hook absent in restricted
mode. The cross-client path is tested with offline clients, not measured here.

| Parent instructions | Processes | Seconds | Input incl. cache | Cache read | Output | Estimated USD | Shell calls | Generated tests | Independent cases |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Solo, no split tool | 1 | 9.48 | 7,167 | 5,757 | 930 | 0.01550 | 3 | 10 | 12/12 |
| Decide whether help is worth a separate turn | 1 | 9.52 | 7,963 | 5,418 | 929 | 0.02000 | 3 | 10 | 12/12 |
| Assign tests to helper after fixing the script | 2 | 22.23 | 20,391 | 14,894 | 2,002 | 0.04346 | 7 | 22 | 12/12 |

Elapsed time is wall time around the parent CLI call, including any wait.
Usage sums completed Processes. Assigned: parent $0.02402, helper $0.01944.
The parent called `split` once. The returned patch's added lines matched
the integrated `test.sh` byte for byte. All three generated suites passed
when rerun in the offline development sandbox. No integration failures in
one split; call counts do not measure duplicated effort.

One run per condition, different prompts and cache states, no randomization.
The optional tool increased the served schema from 620 to 1,101 bytes;
that alone cannot explain the price difference. These are CLI estimates,
not invoices. Two earlier solo diagnostics failed on a Claude progress event
before usage was recorded. They are excluded, not counted as free calls.

## Reproduce the task

Start `match.sh` with `case "$2" in "$1"*) exit 0;; *) exit 1;; esac`.
Point `knowledge/index.md` at `spec/sections/R3/F1.1-scope.md` with the
following synthetic requirement, not a Manager requirement:

> Given two nonempty normalized relative paths, `sh match.sh SCOPE PATH`
> exits 0 for an exact match or slash-separated descendant and 1 otherwise.
> Dot scope matches all paths. Treat metacharacters and spaces literally.

Ask the parent to read the index and requirement, fix the script, add and
run a short POSIX `test.sh`, and leave knowledge unchanged. Vary only the
help instructions above. For assigned help, require the parent to inspect
the returned patch and decide whether to apply it.

Independently run the following `(scope, path)` pairs in a sandbox:

- Exit 0: `(a, a)`, `(a, a/b/c)`, `(., a/b)`, `(a*, a*/x)`, `(a b, a b/x)`, `(-x, -x)`.
- Exit 1: `(a, ab)`, `(a/b, a/bc)`, `(a*, abc/x)`, `(a?, aa)`, `(x, z/x)`, `([a], a/b)`.

For an offline protocol check on macOS, run `go test ./tests -run TestNativeDevelopment`.
