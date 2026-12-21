# Read and write for a shared environment — lab prototype

`./lab objects` runs [scripted scenarios](../cases/objects.mjs) against a
[single in-memory owner](store.mjs) and two fixed shell controls in a throwaway
directory. Not live tools, a model benchmark, or an OS-level locking guarantee.

## Prior art

- [Anthropic editor](https://platform.claude.com/docs/en/agents-and-tools/tool-use/text-editor-tool): ranged views, character limits, exact replacement and ambiguity feedback.
- [OpenAI apply_patch](https://developers.openai.com/api/docs/guides/tools-apply-patch): structured create/update/delete with host-side application and validation.
- [Aider](https://aider.chat/docs/more/edit-formats.html): search/replace reduces output versus rewriting the whole file.
- [SWE-agent ACI](https://www.swe-agent.com/latest/background/aci/): 100 lines worked well in their viewer, not a universal optimum.
- [HTTP If-Match](https://www.rfc-editor.org/rfc/rfc9110#section-13.1.1): conditional writes to prevent lost updates. This is a design analogy, not a network service.

## Small interface, different needs

- Read one text object by host-scoped ID, 1-based start, count up to 100,
  8 KiB per page. Follow `next` with `revision` to avoid mixing snapshots.
  Empty files work. Long single lines need a different view. Optional direct
  Edda references are paths only, at most two, filtered before indexing.
  Use `context:false` for a clean read. Never infer subscriptions or inject chat.
- Create only if absent. For a small complete read, replace against the
  observed revision. For surgical work send one or several exact old/new spans
  against the same revision. Require unique, non-overlapping matches entirely
  within the latest read window. No partial edits on failure. Reread on conflict.
  Nothing parses or executes Markdown. Code and knowledge use the same path;
  a correction or observation can be an ordinary page edit.
- Keep Bash for discovery, tests, generators and bulk refactors. No implicit
  rename, deletion, binary editing, multi-file transaction or autonomous merge.
  A shared mutable file and separate worktrees are different problems: worktrees
  require integration review even when each local save succeeded.

## Limits and result

In the scripted schedule two Actors touched different settings. Blind snapshot
replacement lost one. Guarded Bash and the shared owner both preserved both
changes after rereading. The advantage here is a default check, not capability
Bash lacks. Not evidence of better agent performance. First run had a lab
assertion error for absent context; fixed by checking property absence.

The host must isolate workspace lifetimes and recheck grants on every call.
An observed external save was simulated. Comparing a hash then renaming a file
is **not** atomic against arbitrary concurrent Bash/editor writes. Before live
use choose a cooperating writer boundary or separate worktrees, safe path and
link handling, bounded file access, and an explicit conflict/diff review path.
Do not silently expand shell permissions. Real tool schemas also cost context:
measure voluntary adoption, correctness, conflict recovery and total tokens
versus Bash on matched tasks before changing the harness.
