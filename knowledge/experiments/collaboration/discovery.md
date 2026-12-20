# Can a small signal surface useful expertise?

On 16 December 2026 we tried two deterministic operations in Manager's private development board. The agent can ignore both. `map` suggests at most two document paths linked to facts already observed. `find` returns at most one matching line from each of five local Markdown files. Neither chooses a skill, imports a document into the role, nor requests an agent.

## Specificity changed the result

The first [width note](../../techniques/terminal-rendering.md) linked to `github.com/gdamore/tcell/v2`. All 11 terminal files importing it were eligible, including keyboard handling. Changing only the document link to `github.com/rivo/uniseg` narrowed this to four: chat, Markdown, view and the formatting regression tests. The keyboard handler stopped receiving the signal. This is measured exposure, not a relevance score. Broader topics may need broader links.

The Markdown renderer separately discovered the [formatting note](../../techniques/markdown-fidelity.md) through Goldmark. No file names had to be hard-coded in Manager. An offline native-client fixture also wrote an uncommitted `SKILL.md`, discovered its path before a split and found its contents by a subsequent explicit query. The hint alone contained no procedure text.

## Cost of a lookup

One local macOS checkout, 102 Git-visible knowledge Markdown files before adding this report. Alternate the prior and prototype `map.sh` on the same files, 12 times each per scope. Exclude the first sample of each; report the median subprocess wall time. Both scripts saw the same new link lines. Reconstruct compact JSON with an empty `now` object for both. The new response replaces an old `why` excerpt with a shorter `related` path for split.

| Scope | Prior ms | Prototype ms | JSON byte change |
| --- | ---: | ---: | ---: |
| internal/cli/center_markdown | 49.02 | 50.49 | +101 |
| internal/cli/center_view | 49.79 | 50.24 | +57 |
| runtime/split | 50.31 | 50.66 | -16 |
| runtime/handoff | 47.57 | 47.32 | 0 |
| internal/board/needs | 50.35 | 50.54 | 0 |

Timing sampled before narrowing the width link. These five scopes have the same links after narrowing. Measurements exclude provider calls, tool schema, board access and sandbox startup. They are not token costs or a claim that the change saves money.

## Keyword misses matter

On this corpus, seven of ten exploratory queries returned a hit. `slow redraws` found the width note. `cache reads`, `terminal rendering`, `working tree`, `approval`, `latency` and `scope map` also returned lines. `independent agent`, `context efficiency` and `helper cost` did not. The [helper experiment](split.md) calls the amount “Estimated USD”. Its explicit link from `runtime/split.go` surfaced it despite that vocabulary gap. Five subprocess runs per query gave medians from 13.26 to 16.59 ms. A hit does not establish usefulness. Adding this report changes the searchable corpus, including the example query terms.

Use the narrowest reliable link, leave low-confidence discovery to explicit search, and keep `focus` available when only shared activity matters. The next comparison would need real tasks and a check of whether following a lead changes correctness, repetition or total spend.
