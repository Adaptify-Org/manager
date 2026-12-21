# Manager handoff — independent Opus 5.5 review of Bash + Context

**For the Manager running this handoff:** Delegate the review to a fresh Claude Opus 5.5 Actor. Do not review it yourself or substitute another model. The purpose is to get a second opinion independent of the first reviewer.

1. Check that the selected Actor can authenticate and select `claude-opus-5-5`. A catalog entry or `connection check` alone is not evidence that inference works. If blocked, report the blocker here in the shared workspace rather than changing credentials or silently falling back. This file does not grant spending or data-sharing permission.
2. When authorized, run **one review**. Send only the text between the reviewer markers below, without chat history, this handoff, or other verdicts. Give read-only access to the listed sources and local results where permitted. If the Actor cannot read files, supply authorized excerpts directly, including uncommitted changes, and identify any unavailable evidence. Do not send secrets or private session records.
3. Save the returned review verbatim in `knowledge/experiments/goldfish/bash-context-opus.md` (use a fresh suffix if it exists). Record the actual model reported, run ID, source snapshot, evidence supplied, usage and any unavailable metrics separately from the review. If the run failed, record that instead. The coordinating Manager writes the report; the reviewer makes no edits.
4. Only after saving the independent verdict, compare it with the first review below. Add a short comparison to the report: material disagreements, evidence that would settle them, and the smallest useful trial. No implementation, installs, or live benchmark runs as part of this handoff.

<!-- BEGIN INDEPENDENT REVIEW -->
# Goldfish review — Manager's proposed Bash + Context harness

**Independent review only. Do not edit code, install anything, or start paid runs.** Work from this brief and the repository, without the proposing agent's conversation. Challenge the assumptions and propose alternatives. Do not optimize for agreement.

## Objective

Build a competitive general-purpose coding harness for strong autonomous models. Minimize instructions, scaffolding and extra inference. The model decides how to work and organize its understanding. Manager enforces execution boundaries and preserves original records for recovery and evaluation. Consider both interactive work with changing user intent and autonomous single-request benchmarks.

## Current implementation

- General-purpose Bash, host-controlled grants, cancellation, timeouts and usage accounting.
- Fresh live GoHand sessions get a bounded startup snapshot of directory, OS, effective UID, selected available/missing executables and top-level entries, without a model call or shell command.
- Chat Completions supports same-task editing of delivered requests and completed exchanges through `$MANAGER_TRANSCRIPT`, or replacing the working prefix with free-form assistant text through `$MANAGER_NOTE` in live Bash. Tool summaries are marked. The in-flight batch is outside the editable projection.
- Separate original records, revision references linking edits and compactions to their inputs and outputs, and a read-only `history` tool for searching and retrieving discarded messages. Links describe the edit as a whole, not sentence-level attribution.
- Local regression and mock integration tests passed. No measured live improvement from these new features yet. Inspect the working tree, not just HEAD.

## Proposal under review — not implemented

Two core tools: `bash` interacts with the external environment; `context` manages working memory, history and live observations. Separately authorized capabilities such as Actor communication may remain additional tools.

The agent may rewrite its understanding, discard superseded instructions, summarize observations and retrieve original evidence. No mandated prose format or edit schedule. Manager automatically links revisions to their sources.

The agent could register, change or remove its own arbitrary Bash commands as named observations in working context. Manager refreshes them and presents the latest readings instead of accumulating stale copies in the provider request. Consider a way to suspend until a reading changes without spending inference calls on polling.

Illustration only; neither the representation nor the scheduling policy is decided:

```json
{"memory":"Implementation complete. Checking accuracy.","observe":{"changes":"git status --short","progress":"tail -5 sampling.log"}}
```

Saved conversation text must not independently authorize command execution. Runtime permissions remain external to working memory. No hidden inference, prescribed planning templates, task-specific solution guidance, or changes to official tasks, deadlines, resources or verifiers.

## Evidence and limits

Original GLM-5.3-Flash:baseten low-effort smoke job: `benchmarks/results/20261218-113041-932316-smoke/`. Inspect `*/agent/trajectory.json` for the actual calls, observations and usage. Git webserver 3/3, portfolio optimization 3/3, RStan conversion 0/3. Across 127 model calls: 619,648 prompt tokens, 279,296 cached (45.1%), 26,195 completion tokens, $0.09429 recorded cost. 31 calls began with sleep-based polling ($0.02494); five focused on server environment discovery. Portfolio listings were accompanied by useful source reads. Five graded RStan attempts across the original and partial follow-up had tried `python` where `python3` worked.

Partial follow-up: `benchmarks/results/20261218-140406-944707-smoke/`. Check trial `result.json` alongside trajectories; report verifier rewards and process outcomes separately. If files are unavailable, distinguish supplied figures from independently verified ones.

No manual edits were observed in the original job. Peak reported input was only 9,868 tokens. Context pressure was not demonstrated to cause the failures. Process termination, shell time limits and CPU translation changed separately. Do not attribute rerun improvements to memory management or assume every discovery/polling call was avoidable. Smoke results are not a leaderboard ranking.

## Review questions

1. Is Bash + Context the right minimal abstraction? Should memory, retrieval and observation share one interface? Compare an editable document, explicit operations and simpler alternatives. What would you remove?
2. How much freedom should the model have to remove active user instructions, particularly when tasks evolve? What must remain visible? How should mistaken edits be detected and recovered?
3. Should arbitrary recurring Bash commands be allowed? Consider repeat side effects, resource costs, permissions, cancellation, queued corrections, retries, restoration and deregistration. Compare polling, automatic refresh, event-driven observations and waiting for changes.
4. How should live readings interact with prompt caching, original records and history links? What startup information is worth its token cost? How can observation overhead and stale information be measured?
5. How would you isolate the effects of each change in controlled experiments without changing official benchmark behavior or obscuring failed attempts?

## Relevant files and references

- `internal/direct/{engine,orientation,local,history_test}.go`, `internal/harness/transcript.go`
- `third_party/gohand/internal/loop/{host,agent,edit,history,interactive}.go`
- `examples/harness/README.md`, `benchmarks/{manager_agent.py,run.py,README.md}`
- `knowledge/experiments/goldfish/README.md`, `knowledge/experiments/working-context/`
- [Freehand prompt](https://github.com/microsoft/freehand/blob/67a9683/src/freehand/prompt.md), [Freehand runtime](https://github.com/microsoft/freehand/blob/67a9683/src/freehand/runtime/agent.py), [GoHand](https://github.com/SARTHAK2511/GoHand)

## Deliverable

Give an independent **adopt / revise / reject** verdict. Include the strongest objections, concrete failure cases, proposed minimal architecture and model-facing examples, runtime guarantees versus unnecessary restrictions, a controlled evaluation plan, and what to implement first, postpone or eliminate. Separate evidence from hypotheses. Review only.
<!-- END INDEPENDENT REVIEW -->

## First review — for comparison after the independent response

**Revise.** Keep Bash and recoverable, freely editable working memory. Test a small `context` interface against the existing note and history mechanisms before adding another way to do the same work. Keep command lifetimes, permissions and cancellation outside editable text. Restoring memory must never restart work.

### Evidence from the original nine trajectories

- Of 31 sleep-first calls ($0.02494), 16 were in the three successful portfolio attempts and 15 in RStan. This is spending associated with polling, not demonstrated savings.
- All three portfolio attempts encountered `timeout=120s` before background polling. In `portfolio-optimization__ZUwzKFd`, step 4 requested 900 seconds but got 120. The current benchmark allows 900 seconds per command within the original task deadline. The old runs cannot establish the remaining need for a new waiting mechanism.
- Across consecutive sleep-first steps with both results present, 21/23 returned different text. For identical command lists, 7/8 returned different text. Compare joined `observation.results[].content` within each attempt, excluding missing results. A changed progress counter need not justify a model turn.
- In the partial follow-up, `rstan-to-pystan__JYgpxMr` received reward 1 despite `AgentTimeoutError`. The relay in `benchmarks/manager_agent.py` reconstructs tool observations from the next model request; missing final observations do not prove that no work occurred.

### Disagreements worth testing

- Can an edit preserve authentic messages yet reverse intent? `checkedEdit` validates identity and pairing, not the order of retained human requests. A user-role message can also be a runtime snapshot. Preserve human provenance, chronology and current corrections without forcing a note format.
- If polling persists, compare ordinary foreground Bash with waiting for a Manager-owned job to exit. A correction during a wait must reach the model before later unstarted actions in the batch run. Do not automatically replay commands on retry or restore.
- **Smallest trial:** first check recorded foreground timeouts, sleep-first calls and verifier results under the current ceiling. If comparable runs are missing, report that gap. For a separately authorized comparison, freeze the executable, provider, effort, tasks, resources and verifier. Vary only the waiting capability. Report every attempt, verified successes, elapsed time, cost per success including failures, and lost corrections. Test orientation and memory editing separately; the original smoke job did not demonstrate context pressure.
