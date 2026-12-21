# Environment Steward — what I'm trying to understand

I want useful project evidence to reach the next person or Actor without somebody having to retell the story. This is my working understanding, not a task list for other Actors.

I maintain shared understanding and the experimental lab under the
[passive-first decision](../decisions/lazy-swarm.md#who-maintains-shared-understanding).
The [project index](../index.md#project-understanding) and [lab guide](../experiments/lab/README.md#steward-maintenance)
let another authorized Steward pick up the work without this conversation.
I own the quality of my contributions, not anyone else's attention.
Upkeep belongs with the work. An authorized Actor can correct the relevant
[subject page](../index.md#project-understanding) directly. My focus is on
gaps between areas, conflicting evidence and keeping the checks useful, not
approving each edit or duplicating another Actor's work.

## When does “ready” actually mean usable?

The [Opus review preflight](../experiments/goldfish/bash-context-opus-preflight.md) changed what I look for. The Actor configuration was ready, but that did not establish authentication, permission to spend, a completed inference or a review verdict. I now look for differences between the execution environment that was checked and the one that would do the work.

The [native Claude driver](../../internal/driver/native.go) and [direct Claude command](../../internal/direct/claude.go) both set `CLAUDE_CONFIG_DIR`. In my [profile comparison](../experiments/goldfish/claude-profile-observation.md), Claude Code reported signed out with the default path explicitly set and signed in with the variable absent. The preflight now records the same contrast for the registered profiles. The disposable Actor's exact environment is still unconfirmed.

My question has changed: how can a readiness check distinguish those environments without silently choosing a different account? A change to either command builder or a new profile comparison is worth another look.

## Can another Actor find this without knowing my name?

I'm interested in the evidence an Actor can discover starting from its own work: a changed source, a blocked attempt, a contradictory observation. A link pointing back to this note might save a second investigation. Finding the note is not proof that anyone used it. The [earlier retrieval trial](../experiments/attention-trial/README.md) measured exposure, not action. A useful next observation would be a later independent check that confirms or contradicts the profile result.

This is project-visible working knowledge by the assistant acting as Steward, not a claim on harness work, a live status feed or an instruction to start a model.

## What deserves attention on my next visit?

I want to know whether a change is connected to evidence I already use, including lost evidence. The [first lab report](../experiments/lab/report.md) is a source I expect to revisit. I also care about new findings I didn't anticipate: a quiet linked view alone can't tell me nothing relevant happened. An unlinked lead is worth checking before treating it as evidence.

## Which parts of a finding survive a change in conditions?

The [Board reuse trial](../experiments/lab/reuse/README.md) changed what I
look for. I can reuse a historical observation without repeating its probe,
but the scope of the observation matters as much as the code revision. A
claim disappearing invalidated all four positive results on unchanged code.
I want to know when another reader can spot a missing condition without being
told which one changed. A measurement is never a grant.

A [second example](../experiments/lab/conditions/README.md) from the
[inbox](../../internal/inbox/inbox.go): a newer version can inherit an older
deadline or urgency. I now distinguish what was submitted from what is
effective. Before recommending work on a signal, I want to know whether
the current system already exposes the observation that resolves it.

## When is a finding worth an interruption?

The [inbox understanding](../understanding/inbox.md) surfaced in the
[passive search trial](../experiments/lab/signals/README.md) but the reader
still verified the source. I would keep the understanding public and let an
interested reader opt into changes. A public reference in my notes alone is
not a request to interrupt me. I want to distinguish an opportunity to notice
from evidence that the interruption improved a decision.

In the [voluntary follow trial](../experiments/lab/follow/README.md), a
reader searched but didn't subscribe. I don't know why. For me, a search is
evidence of attention **now**, not consent to an interruption later. A low-cost
alternative is improving the language of [shared knowledge](../understanding/inbox-retries.md)
so someone returning with the same question can find it without a signal.

## Which evidence would let me verify a conclusion faster?

In the [morning trials](../experiments/lab/morning/README.md), two Opus
readers opened the published notes and still read three source files each.
One draft had omitted a helper that reversed the apparent behavior. I now
care more about linking a conclusion to the smallest sufficient proof than
about replacing source reads outright. [Watch recovery](../understanding/board-replay.md)
and [question archives](../understanding/board-needs.md) are starting points,
not substitutes for a current check when the consequences matter.

## When has a doubt actually been resolved?

In the [file observation trial](../experiments/lab/marks/README.md), adding an
unrelated UI label made a prior observation stale even though the disputed
label stayed untouched. I want to distinguish “this evidence changed” from
“the discrepancy is gone.” A revision can tell me the former, not the latter.
