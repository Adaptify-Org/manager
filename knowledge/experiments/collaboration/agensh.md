# Which events deserve another model turn?

**Research, not a routing policy.** The task tree tells us who is responsible
for integrating a result. It need not be the path every message travels.
Test whether the person or worker who can act gets the right evidence *before
an avoidable mistake*, without making the strong partner read every update.

## What Agensh actually does

Source: [Microsoft Agensh at b1b4a11](https://github.com/microsoft/Agensh/tree/b1b4a11e67d5dae759240b56c2babbbbf1344f73).
The [paper, §2 and Appendix B](https://arxiv.org/abs/2609.26781),
[1.5 report](https://agens-harness.github.io/project/v1-5/) and public replay
are different evidence. Do not assume the September replay ran today's code.

* Workers discover, claim and integrate work as peers. Gitea holds the work;
  Mattermost carries team announcements and direct messages. The
  [worker instructions](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/skills/library/worker.py#L47-L78)
  recommend a DM for an imminent collision, not a report to a coordinator.
* The [shared board](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/core/board-service/README.md#L3-L34)
  retains brief typed claims, observations, facts and failed approaches (100
  characters); patch summaries and suggestions (300) can point to longer
  details. The service checks form, not the truth of evidence. A 1.5 suggestion
  crosses ownership boundaries: the owner should adopt it or explain why not.
  The suggestion is visible to the team, not a private message.
* **Already working:** [the tool wrapper](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/core/agent/mcp/notice_shim.cjs#L302-L339)
  can append DMs, urgent notices and unread peer notes to an infrastructure
  tool result. This does not interrupt an arbitrary running process. It saves
  a dedicated prompt only if the next model call would have happened anyway.
  Added text and its later replay can still cost tokens.
* **Between turns:** a [per-worker router](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/core/mini-router/src/dispatcher.ts#L81-L111)
  consumes queued events in batches and skips messages recorded as shown.
  A pending batch can [start a turn](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/core/mini-router/src/dispatcher.ts#L233-L265);
  ordinary group posts wait for a boundary. Large group batches keep the
  [newest 32 inline](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/core/mini-router/src/group_messages.ts#L64-L78),
  save the full batch and indicate earlier mentions. A routine board note
  is available on reads, not itself a universal wake. Special run-phase
  events and optional skills differ: the [software project pack](https://github.com/microsoft/Agensh/blob/b1b4a11e67d5dae759240b56c2babbbbf1344f73/tasks/software_project_example/skill_pack.py#L1002-L1026)
  can prompt idle workers after ten minutes. Do not transpose that to an
  expensive personal conversation by default.

## What we measured

One [public ProgramBench replay](https://agens-harness.github.io/project/replay.html),
1,024 slots. Download the HTML as a file, then run `python3 agensh_replay.py
/path/to/replay.html` from this directory. The [counter](agensh_replay.py)
pins its SHA-256, sums post **counts**, not rows, and checks the published
coverage totals. No model calls, no execution of upstream code.

| Observation | Result |
|---|---:|
| Successful Mattermost posts | 144,290 |
| Direct to another worker | 140,986 (97.71%) |
| Channel or unresolved | 3,304 |
| Median distinct direct contacts per slot, either direction | 73 |
| Direct posts targeting the ten busiest recipients | 2.44% |
| Successful board writes | 148,079 |
| `CLAIM` / `FAIL` | 74,700 / 56,472 (88.58% together) |

Direct traffic was distributed. But **posts are not reads**: if a channel
post reached 43 workers on average, channel exposures alone would outnumber
all direct posts, assuming one recipient per DM. This is a sensitivity check,
not measured fan-out. `FAIL` is a recorded dead end, not necessarily a failed
run or a request for help. Content-free aggregation does not identify which
alerts changed decisions, the model requests they caused, or the cache cost.
The 1.5 benchmark changes session lifecycle as well as communication; its
performance gains cannot be attributed to suggestions alone.

## Measurement before automation in Manager

We already separate [inbox delivery](../../../runtime/inbox.go) from
[admission of a paid Board turn](../../../runtime/participation.go). The
[task-panel experiment](../../../examples/work/README.md) instead carries a
bounded list of direct child questions on the parent's **next** turn. It
cannot notice a silent worker or rescue a blocked root by itself. Neither
mechanism demonstrates that a stronger model is needed.

Start with a frozen set of decisions, not a count of tasks or notifications.
Include routine completions, duplicated and stale notices, a shared-file
collision, a silent failure with no notice, and a dependency that invalidates
a sibling's result. For each, record the affected owner, revision, independent
check, earliest useful time and last safe decision point **before** comparing
policies. Keep related cases together when splitting calibration and held-out
roots. Have two people independently label ambiguous cases if available;
report disagreement and unknowns rather than letting a sender grade itself.

1. **Replay without inference.** Compare passive retrieval, owner-targeted
   delivery on an existing turn, and a hypothetical immediate wake. Count
   unique incidents, not repeats. Precision = warranted, correctly addressed,
   timely alerts / all alerts. Recall = incidents reached in time / all
   incidents requiring intervention, including those with no signal. Report
   late, duplicate and wrong-owner deliveries separately. A replay measures
   opportunity, not whether an intervention would have helped.
2. **Only after that, a separately authorized paired test.** Freeze the same
   starting work, budget and acceptance checks. Compare no alert vs targeted
   alert with the same model first. Test model strength separately. Score
   merged root outcomes with independent checks, regressions, elapsed time,
   human interruptions and extra strong-model calls. Include parent, worker,
   reviewer, retries, failed requests and verification costs. Separate cold
   inputs, cache writes, cache reads and output; do not double-count cached
   tokens. Report missing usage as unknown. Compare cost per verified root
   including failed attempts. Keep paired counts and uncertainty by root.
3. **Reject a noisy rule.** Do not ship on higher delivery counts. Require
   fewer missed consequential cases or less total cost for comparable
   verified outcomes, without hiding new failures or user babysitting.

Local counterexamples: [showing an intention did not assign the edit](awareness.md),
[accepted claims changed who acted](commitments.md), [forced reviews did not
change either verdict](../goldfish/README.md), while [one correction changed
one of eight answers](../lab/morning/README.md). These are small, different
experiments; they are not pooled evidence for an automatic threshold.
