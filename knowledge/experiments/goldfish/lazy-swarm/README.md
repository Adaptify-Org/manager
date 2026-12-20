# Lazy Swarm design review · 19 December 2026

**Decision recommendation: keep Bash, existing permissions and project verification. Do not ship a new feedback channel on this evidence.** The problem to measure is stale current guidance left after an otherwise correct change, not whether an Actor called a tool, wrote a script or read a file.

[Independent brief](brief.md) · [Raw Goldfish-style review](review.md) · [Lab results](../../lab/report.md)

## Findings, by priority

1. **The clearest error is a false historical attribution.** In the [migration control](../../lab/failure/records/migration-A.json), the new numbers were put under the old revision's experiment. The writer also changed the independent boundary test to follow the implementation constant. A green run then cannot detect the same accidental limit change. The two [later migration writers](../../lab/failure/README.md) preserved the old evidence but left current guidance stale. All this happened in disposable copies. The actual checkout still agrees at 128. No actual 256 migration is proposed.
2. **The added channel has not earned its cost.** [Related paths](../../lab/passive/README.md) gave no extra note exposure; the [failure hook](../../lab/failure/README.md) delivered leads but no extra durable correction in the completed migration pair. The [observation experiment](../../lab/marks/README.md) did transmit evidence. It did not demonstrate better maintenance. Keep the distinction between those outcomes.
3. **Avoid generalizing the experiments.** Shell plus read showed [0/6 uses](../../lab/readarm/README.md) on editing tasks. Eight of twelve offered write [used it](../../lab/handles/README.md). Three fresh readers ran prewritten scripts, but [repeated requests](../../lab/recurrence/README.md) did not produce helpers. These are not measurements of the same question. Small synthetic projects, one model family, incomplete pairs, and ceiling effects limit claims. The studies do not establish how often actual project changes leave misleading guidance or what it costs to fix.

## Independent review and corrections

Fresh tool-free Opus 5.5, one turn, no transcript or checkout, selected project brief. This tested independence of context, not a second model family or the external CortexOS driver. The brief selection itself can bias a review.

- Agree with leaving shell primary and not adding standing instructions. Preserve evidence provenance. Disagree with introducing a claim-level model yet: first test two Markdown headings and an existing named test.
- The status 0 problem was a *failed detector assumption*, not a verified Manager verification bug. [Bash lists](https://www.gnu.org/software/bash/manual/html_node/Lists.html) return the last command's status. [Manager verification](../../../../Makefile) already propagates nonzero Go test status before generating the Edda view. Do not impose global shell flags. Only treat structured output from a trusted runner as evidence for durable state.
- A guarded write can reject a stale snapshot only at a cooperating boundary. Arbitrary writers remain outside that guarantee. Keep [existing checkout isolation](../../../../README.md) and do not infer safety from the [scripted schedule](../../lab/objects/README.md).
- The reviewer saw no budget figures in the brief, not an absence of cost measurement. Several reports include CLI estimates; these do not show sustained return. Some experiments contained read-heavy tasks, though the dedicated-read comparison did not. One writer did change a page, but unsafely.

## External evidence

- [Evaluating AGENTS.md](https://arxiv.org/abs/2602.11988): no general success benefit and >20% higher average inference cost in the authors' settings. [On the Impact of AGENTS.md](https://arxiv.org/abs/2601.20404): 124 pull requests across 10 repositories, 28.64% lower median runtime and 16.58% fewer output tokens. Distinct outcomes and samples; neither measures accuracy of shared project knowledge after a migration.
- [Go testable examples](https://go.dev/blog/examples) and [rustdoc tests](https://doc.rust-lang.org/rustdoc/write-documentation/documentation-tests.html) demonstrate how ordinary verification can exercise examples. Neither proves arbitrary prose. Prefer existing behavioral tests to another checker when they already express the disputed behavior.
- [W3C PROV-DM](https://www.w3.org/TR/prov-dm/) distinguishes a revision from its source. Use that distinction without adopting its schema: a new result must not inherit the historical run's attribution.

## Smallest next check (proposed, not run)

Before more model calls, look for a real instance of this error outside the lab. If recurring, compare the same 128→256 migration with the existing mixed page vs otherwise identical text grouped into **Current behavior** and **Historical evidence**, with the verification reference beside the current statement. No new runtime or instruction. Score all three together: correct current advice, unchanged historical result and revision, independently pinned new behavioral boundary. Count an unchanged stale page and a falsely reattributed edit as different failures. Drop the intervention if the split does not improve the joint outcome. Do not build a dependency engine to solve an unmeasured problem.
