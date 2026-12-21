# Who decides what to work on next?

**Design direction for Manager — the lazy swarm.** Share the state of work
without giving one agent control over all work. This is a direction for the
architecture, not a description of today's runtime.

## Three architectures

### 1. Traditional orchestration: a manager assigns work

```text
            Human
              │
         Manager agent
        /     │      \
   Planner  Executor  Reviewer
```

The manager decomposes the request, assigns work and integrates the answers.
If every change of direction goes through that agent, its attention and
context become the team's bottleneck.

### 2. Agensh: peers organize around a shared objective

```text
               Human → Objective
                          │
          Shared repository, board and chat
               ↕          ↕          ↕
             Agent      Agent      Agent
```

In [Microsoft Agensh](https://github.com/microsoft/agensh), workers observe
progress, discover subtasks, claim them, verify results and integrate changes.
No central model has to plan every contribution. The lesson for Manager is
**independent work discovery**, not a dependency on Agensh.

### 3. Manager: work persists while people and agents change focus

```text
                    Human attention
                           ↕
        ┌─────────────────────────────────────┐
        │           Shared work map           │
        │  Goals          Needs    Blockers   │
        │  Claims         Trails   Findings   │
        │  Dependencies   Evidence Artifacts  │
        └─────────────────────────────────────┘
                ↕          ↕          ↕
             Partners    Teams     Services
```

**Work belongs to the environment, not to an agent, conversation, team or
run.** The personal partner is one participant, not the gateway through which
all work must pass. Several goals can coexist. A person can change priorities
without cancelling unrelated work or losing the evidence behind it.

Use a **graph** to connect work and discover opportunities. Use **temporary
trees** when a task needs splitting and someone must integrate the results.
Use the **board** to see and steer both. Manager provides storage, discovery,
permissions, budgets and execution; it need not decide what every agent does.

## Who maintains shared understanding?

**Decision: passive discovery first.** Project knowledge and code form the
shared environment. The Board is one view, not an assignment queue for the
swarm. A current question takes precedence over past attention. Searches,
reads and references are not subscriptions. A notification requires an
explicit preference; even then delivery doesn't authorize work or spending.

- **People** set responsibilities, grants and resource limits.
- **Manager** enforces the grants and execution boundaries. **Edda** connects
  the authorized records and source references. Neither decides what is true.
- **The local lab** compares selected inputs with the latest verification
  when asked. It runs the named tests only on explicit verification. A change
  is a reason to recheck, not proof the conclusion is wrong. Passing tests
  cover particular examples, not every sentence.
- **The Environment Steward** is a replaceable Actor role, not a daemon or a
  special privilege. It maintains the lab and evidence links, checks disputed
  claims, and can correct, qualify or retire findings within its grants. Any
  authorized contributor can add contrary evidence or improve the same page.
  No Actor has to publish a report or maintain a watch to work here.

The [Steward's working note](../actors/steward.md) and [lab guide](../experiments/lab/README.md)
are the handoff. Today the assistant fills that role during active sessions.
There is no scheduled Steward, automatic inference or background rewrite.

## The personal Manager in the TUI

The **personal Manager** is an Actor role, not the runtime and not the
terminal process. The TUI is where you talk to that Actor and where you can
also inspect the Board directly. The runtime stores work, enforces grants and
budgets, and reports what actually ran. It does not need a manager model to
operate. A model, a chat and a running Process are not the Actor's identity.

The personal Manager helps you keep track of intentions, decisions and loose
ends. It can answer “where were we?” by comparing private commitments with
current, authorized observations. It should distinguish a remembered request
from an accepted handoff, a live claim and a verified result. An unanswered
question is not automatically a task, and a reply does not close one.

For example, asking about the TUI engine while exploring agent collaboration
should leave the collaboration question available to revisit. Changing focus
does not cancel independent work or authorize starting a worker. If no one
has picked it up, the Manager should say so rather than imply progress.

This role grants no special authority. Private notes and conversations are
not shared goals. The TUI can show the human information that the Actor is
not authorized to receive. Publishing, delegating and spending still require
their respective permissions and review. Other Actors can ignore the personal
Manager, work directly with the shared environment, or use Freehand unchanged.

**Current boundary:** the direct chat can explicitly attach a registered MCP
Actor for messaging with `/connect TEAM ACTOR`, or request limited team status
with `/team NAME`. Neither automatically creates a persistent personal Actor
or gives it access to everything displayed in the TUI.

## What this means in practice

- **Be lazy.** Recording an idea does not authorize execution. Check existing
  work first. Split only when the work benefits from it. Leave capacity idle
  when nothing useful and authorized needs doing.
- **Use the board for current work.** Claims show who is working where. Failed trails
  and findings show what others can learn. Route requests and answers to the
  people or teams who can act on them. A claim can expire without erasing
  the work it covered.
- **Keep missions separate from infrastructure.** A mission may finish or go
  dormant. The shared map stays available. It connects what *should be*
  (specification), what *is* (code and runs), *why* (decisions and evidence)
  and *now* (live activity). A shared map does not make private chats public.

**A test for the design:** While one team investigates context loss, you
capture an idea about team communication and switch your attention to it.
Later, a different team can discover the unfinished investigation, see what
failed, inspect the evidence and pick up the next question without replaying
your chat or waking the original agent.

## Origins

KB session `43232` and the CortexOS handoff `kb:9409167` proposed splitting
on demand and merging back. Follow-up decisions `kb:9409173` and `kb:9409193`
kept the infrastructure generic and marks alongside messages. The change here
is that **a parent does not have to create a task for a peer to discover it**.
See also Manager's [shared board trial](../experiments/collaboration/manager-board.md)
and [voluntary claim experiments](../experiments/collaboration/commitments.md).
