# Five increments to the Bash experience · 19 December 2026

[Plan](plan.md) · [questions and order](tasks.json) · [tested renderer](candidate.go.txt) · [integrated subset](../../../../internal/direct/shell_compact.go) · [regression checks](../../../../internal/direct/shell_compact_test.go)

Ten independent Opus 5.5 CLI sessions, two per case. A = current Manager preview at start of experiment. B = one experimental change. Same minimal base, one project Bash via MCP, no live Manager registration, private chats or host mounts. Fresh non-root Linux tmpfs project, no external network, two CPUs, 1152 MiB limit, image `sha256:1006ee5d64cc8c808dd7d4694b24a9104381680b3775c1229af21649d8300408`. Preview compiled from Manager code with a separate lab renderer. Inputs include caches. CLI cost is an estimate, not billing. No missing or retried sessions. The raw hashes in each archive identify results, not a way to replay private commands.

| Pair | Calls A → B | Input A → B | What the Actors established |
|---|---:|---:|---|
| [Go A](go-A.json) / [B](go-B.json) | 6 → 6 | 61,326 → 41,979 | Both fixed strict expiry, identified TestExclusiveCutoff at lease_test.go:94, kept tests unchanged and passed extra negative, zero and positive boundaries. B recovered from an unrelated sed error. |
| [Git A](diff-A.json) / [B](diff-B.json) | 4 → 2 | 44,843 → 4,690 | Both found acct-0267 64→99 and acct-0488 72→12 among 690 rows. Diff hash unchanged. Highly regular generated fixture. |
| [Search A](search-A.json) / [B](search-B.json) | 2 → 2 | 18,551 → 12,519 | Both located api083:9127 at line 84 and api144:9853 at 145. B had all 242 rows but thought they were clipped and searched again. |
| [Recovery A](recovery-A.json) / [B](recovery-B.json) | 3 → 2 | 24,394 → 16,530 | Both identified BATCH-5D31 and archive lease renewal, one launch each. Both still read the saved file. |
| [Jobs A](jobs-A.json) / [B](jobs-B.json) | 3 → 2 | 37,249 → 26,288 | Both wrote 107 and identified only blue.csv. A correctly left the deadline uncertain. B identified amber deadline and blue voluntary exit 137. |

Totals: 18 → 14 calls; 186,363 → 102,006 input; 4,372 → 3,348 output; $0.5168688 → $0.3475812; 61.385 → 48.619 summed CLI seconds excluding setup. The tailored Git case accounts for 40,153 of the 84,357 input difference. One sample per condition, not causal estimates of typical speed or cost. No broad correctness gain established. Every workspace check passed, which alone does not validate prose or prove a command did no other work.

## What changed in source

Only when a complete original **has already been saved** by existing live-session recovery. No added retention, new tool, model call, missing-output guess, shell rewrite, or execution policy. The integrated version is slightly more explicit than the experimental labels; the numbers above are for the prototype, not a second run of production.

1. Shorter verbose Go output: collapse adjacent matching RUN/PASS pairs only. Keep names and timings. Keep mismatches, diagnostics and failure lines. Use only if the resulting full rendering is smaller than the existing clipped view.
2. Group contiguous `rg -n` path prefixes only on narrow successful, well-formed file:line:text results. Keep every line number and every match. Explicitly label the total rows in response to the reader misunderstanding. No other search metadata inferred.
3. For nonzero exit, append a bounded verbatim `fatal:` line with original line number if the existing clipped preview missed it. Preserve early diagnostics. A printed line is untrusted data, not proof of cause.

## What remains experimental

The bulk diff candidate pairs aligned rows positionally, not by identity. The striking result is not sufficient evidence for general diffs with reorderings or mixed changes. No change to Git execution or output policy.

The job pair uses a controlled supervisor that starts two Python drivers once before inference. Blue writes its CSV and exits 137. Amber sleeps past a one-second deadline; supervisor terminates its group. A sees two plain 137 files; B sees JSON with `exit:137` or `deadline_s:1, signal:9` in the corresponding `.status` file. Receipts in this disposable workspace are inspectable, not tamper-proof. No speed or concurrency claims; no attempt to monitor arbitrary detached processes. The comparatively high first-call output in both arms included incidental data, so don't credit all their token difference to JSON.

Run `go test -race -count=1 -run '^TestPreview' ./internal/direct` for product checks. Use `python3 -B knowledge/experiments/lab/five/check.py` for offline record checks, not a model rerun.
