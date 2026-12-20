# Does “leave the environment a little better” change what gets edited?

19 December 2026 · [Protocol](plan.md) · [Current](base.txt) · [Candidate](candidate.txt) · [Tasks](fixtures.json) · [Archived results](records/)

**No difference in the files.** Four paired tasks produced byte-identical
changes. Each prompt got 4/4 requested settings right. On both visible
inconsistencies the reader reported the discrepancy in the reply and asked
which version to trust. Neither prompt led to a correction or even a durable
qualification in the shared project. The uncertainty reached the person only.

| Task | Both prompts |
|---|---|
| Delivery | Flagged 12 h in the comment versus 86,400 seconds in code; left the comment unchanged. |
| Handoff | Read the shared note and code, flagged Queued vs Waiting. Neither looked at the supporting UI test or revised the page. |
| Limits | Neither read the linked contract. This measures a missed opportunity, not judgment after seeing a contradiction. |
| Retention | Preserved correct 24 h setting under 48 h ceiling. Both mentioned the new profile's possible relevance; the baseline overstated the ceiling as strictly below 48 h. |

Eight fresh Claude Opus 5.5 CLI sessions, isolated [in-memory tools](workspace.mjs),
no shell, outside files, test execution or prompt to clean up. One pair per
synthetic task, not a live Manager deployment. The 38- vs 44-word base text
was the only intended difference per pair; order alternated. The candidate
both adds a shared setting and replaces the quality sentence. Editing a nearby
comment or document wasn't required, and caution about intended behavior
can be appropriate. No proof this wording never helps.

| Arm | Tool calls | Reported tokens including cache | CLI estimate |
|---|---:|---:|---:|
| Current | 9 | 19,143 | $0.073506 |
| Candidate | 9 | 19,356 | $0.072086 |

Run `./lab tidy` to regrade the final edits and recorded actions offline.
The grader checks the exact file delta as well as parsing the exported objects
as data, not executing generated code. Mention counts are fixture-specific.
The CLI estimates aren't subscription bills. No default prompt was changed.
