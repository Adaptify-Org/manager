# Manager knowledge

- [Current project handover](handover.md) — unified TUI, keeping a session running, recovery, working-tree precautions and Phase 2.
- **What does Manager do?** Start with the [system overview](spec/system.md)
  and the [glossary](spec/glossary.md).
- **What should it do?** Browse the [requirements](spec/sections/R3/),
  [CLI contracts](spec/modules/cli/Manager.md) and [acceptance examples](spec/ac/).
- **How does it fit together?** See the [architecture](../architecture.html)
  and [release plan](../docs/PLAN.md).
- **What changed?** Follow the [iteration history](spec/iterations/).

## Project understanding

**Keep it tidy in the same change.** The contributor who discovers a mismatch
can update the nearest subject note, link the deciding code and test, or mark
what remains uncertain. No permission from a Steward is needed within the
contributor's existing grants. Preserve past observations as historical evidence.
If a discrepancy remains uncertain, a [short observation](experiments/lab/README.md#leave-a-doubt-where-it-matters)
can stay on the page without creating a task or asking the human to decide.
The [scope map](../README.md#look-up-a-scope-before-asking-for-help) picks up
`Related:` paths without a central registration or additional model call.

Use `./lab find 'retry after acknowledgment'` or `./lab find internal/board/board.go` for passive lookup. `./lab verify` checks the four notes against this checkout. No model calls. [Who maintains this?](decisions/lazy-swarm.md#who-maintains-shared-understanding)

- [What does a Board watch replay after an outage?](understanding/board-replay.md) — cursors, refresh and snapshot copies.
- [Where do answers go after resolution?](understanding/board-needs.md) — open needs, archive and replay.
- [When can an old retry be accepted again?](understanding/inbox-retries.md) — the receipt window and still-pending reports.
- [Why can a replacement inbox message already be ready?](understanding/inbox.md) — effective age, urgency and failed delivery.

## Collaboration decisions

- [What is the Environment Steward investigating?](actors/steward.md) — a project-visible interest and its supporting observations, not a work assignment.
- [Who decides what to work on next?](decisions/lazy-swarm.md) — traditional orchestration, Agensh, the lazy swarm and the personal Manager role in the TUI.
- [How can I inspect activity and answer questions in the terminal?](../README.md#terminal-command-center)
- [Why keep answers separate from resolution?](decisions/needs.md)
- [Why recheck a change at review time?](decisions/handoff.md)
- [How can a runner reuse local evidence and a peer’s finding?](../README.md#look-up-a-scope-before-asking-for-help)

## Experiments

[Which events deserve another model turn?](experiments/collaboration/agensh.md) Agensh message routes, replay counts and how to measure missed interventions.

[Morning report: ten studies with Opus 5.5](experiments/lab/morning/README.md) — interest, reuse, independent review and cost.

[Manager lab](experiments/lab/README.md) — one-command offline experiments and the [first Steward report](experiments/lab/report.md) on noticing changes after returning.

[Can direct chat retain history and recover from a failed model call?](experiments/working-context/session-recovery.md)
Offline restarts, forced compaction, bounded retry and private diagnostics.

[How did the merged agent prompt perform?](experiments/working-context/quality/merged/README.md)
Clean replay of six repairs and two contrasting incident recommendations.

[How did the shorter problem-solving prompt perform?](experiments/working-context/quality/short/README.md)
Six frozen tasks, a reproduced regression, and paired incident advice.

[Do Manager and Freehand base prompts change completed fixes?](experiments/working-context/quality/README.md)
Twelve independent patches, withheld tests, a separate robustness probe, and measured usage.

[Which harness differences change behavior?](experiments/working-context/evidence.md)
Crossed prompt and progress trials, tool batching, HTTP recovery and transcript attribution.

[Can Freehand and Manager complete the same engineering session?](experiments/working-context/engineering.md)
Live Luna test failure, edit, independent verification, restart and measured cache use.

[What changed with the embedded GoHand loop?](experiments/working-context/gohand.md)
Same-task Freehand comparison, scope of upstream tests and preserved execution boundaries.

[How do Freehand and the Manager terminal differ?](experiments/working-context/terminal-comparison.md)
Controlled tool execution, terminal captures and same-model first decisions.

[Can the direct harness shorten and recover a conversation?](experiments/working-context/direct.md)
Soft replay pressure, a requested edit, restoration and an unprompted control.

[Does partner guidance help under changing pager limits?](experiments/partner-adaptation/freehand.md)
Freehand, minimal Manager and partner chat with the same receipt format, plus fresh-chat replays.

[Can an Environment Steward make evidence easier to encounter?](experiments/attention-trial/README.md)
Compare identical scripted readers with and without a local Steward’s note-to-test index.

[Can a partner choose which observations to keep?](experiments/partner-adaptation/attention.md)
Agent-selected watches, fixed controls and a changing delivery constraint.

[Can a partner adapt from delivery outcomes without a diagnosis?](experiments/partner-adaptation/pager.md)
Pager limits, temporary Edda receipts and signature carryover.

[Which preferences survive a fresh conversation?](experiments/partner-adaptation/longitudinal.md)
Saved signature versus scoped Edda reminders across a policy reversal.

[When should a partner defer changing its guidance?](experiments/partner-adaptation/README.md)
Edda evidence, temporary cues and replayed actions in separate fresh conversations.

[Can a cue selected by a partner survive a fresh chat?](experiments/partner-signature.md)

[Can a partner distinguish agreement from permission to edit?](experiments/partner-intent/README.md)
Paired live conversation replays with a sandboxed Git patch as evidence.

[When did a fresh Goldfish reviewer help?](experiments/goldfish/README.md)
A small signal and delegation comparison, not a test of conversational intent.

[Can a small signal surface useful expertise?](experiments/collaboration/discovery.md)
Compare exact links and local search without automatic skill loading.

[Can a new agent check a predecessor’s note without replaying the conversation?](experiments/working-context/README.md)
The working context trial uses Edda references, editable notes and a reversible Docker Agent view.

[Can two agents merge findings without deciding which one wins?](experiments/collaboration/README.md)
Two independent writers used separate Yjs replicas. A fresh reader followed Edda citations to check their disagreement.

[Browse the Lazy Swarm evidence notebook](understanding/README.md)
Inspect interpretations, exact source passages and questions to revisit when evidence changes.

[Trace a Lazy Swarm branch with two local Actors](experiments/edda-actors/README.md)
Follow Edda links and check historical contributions without a provider call.

[When is a helper worth a separate turn?](experiments/collaboration/split.md)
Compare solo, optional and assigned help on one Edda-backed change.

## Trace a CLI guarantee to its tests

[Manager.run](spec/modules/cli/Manager.md#run) requires approval to mount a
second checkout. [AC-0009](spec/ac/AC-0009.yaml) describes what happens when
a runner requests write access after the operator approved read-only access.
The case names the [terminal tests](../tests/terminal_test.go) and
[engine tests](../tests/terminal_engine_test.go) that check this behavior.

To check the specification and generate `bin/requirements.json`, follow the
[development instructions](../README.md#development-and-license). `make verify`
passes `--spec knowledge/spec` to the pinned Edda CLI.
