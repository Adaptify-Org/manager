# Open the work, continue the conversation

**Manager / Lazy Swarm · comparative research · 20 December 2026**

[Follow-up: five source audits, runtime probes, six synthetic handoffs and a terminal mock](deep/README.md).

[Design question](brief.md) · [Goldfish review](review.md) · [Manager code check](README.md) · [Lazy Swarm principles](../../../decisions/lazy-swarm.md)

**Start with [Rovai Missions](https://rovai.dev/docs/missions.html) for the interaction, [Kandev Office](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/public/office-tasks.md#use-the-task-detail-and-conversation) for the engineering details, and [Hermes Kanban](https://github.com/NousResearch/hermes-agent/blob/37ed0a66f956e69c7d05689d7cdaa23feedd1cee/apps/docs/content/en/user-guide/features/kanban.md#core-concepts) for background participation.** These are the closest matches I found on different axes, not a feature ranking. I read public guides, code, tests and design records. I did not run these products or verify deployment behavior. Repository links below pin the revisions inspected where available. Product guides can change.

## What are you actually opening?

| System | What persists | What happens when you return |
|---|---|---|
| [Rovai](https://rovai.dev/docs/missions.html) | A Mission with a purpose, a team thread and an execution workspace. Tasks are responsibilities inside the thread. | Open the card in a drawer or full view: the same conversation. Creation, execution, completion and integration are separate actions. |
| [Kandev Office](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/public/office-tasks.md#use-the-task-detail-and-conversation) | A task with discussion, participants, documents, activity and execution sessions. | Simple and Advanced share a durable comment route for ordinary follow-ups. Some attachments take a different path. Opening the workbench alone does not wake the agent. |
| [Multica](https://www.multica.ai/docs/issues) | The issue holds the work, conversation, assignee, status and execution history. [Private chats](https://www.multica.ai/docs/chat) are separate. | Ask another agent for input without giving them ownership. Preview which agents a comment will start. |
| [Paperclip](https://docs.paperclip.ing/experimental/agent-chat/) | One ongoing conversation with each agent, plus [linked issues](https://github.com/paperclipai/paperclip/blob/c5baa10ae6579a0066cde81570e3e41342882281/docs/guides/board-operator/managing-tasks.md). | Explore first; substantial work can move to a task, with results returning to the relationship. A useful counterexample to making every chat a task. |
| [Vibe Kanban](https://github.com/BloopAI/vibe-kanban/blob/09576b3e6589abe3ee11d090fc1abd506bc39272/docs/workspaces/index.mdx#key-concepts) | An [issue](https://github.com/BloopAI/vibe-kanban/blob/09576b3e6589abe3ee11d090fc1abd506bc39272/docs/cloud/issues.mdx#workspaces-section) can link to workspaces, each with repositories and multiple agent sessions. | A different conversation can work against the same files. The execution environment is not the whole objective. |

### 1. Rovai: the strongest match for “almost the same thing”

The [architecture](https://github.com/murray17/rovai-ai/blob/6f499664b2d6a9e5eea01eada991c705e286b7c1/docs/architecture/missions.md#missions) describes a Mission as the enduring purpose of a public team thread. The thread still owns the participants, messages and drafts. The [schema](https://github.com/murray17/rovai-ai/blob/6f499664b2d6a9e5eea01eada991c705e286b7c1/crates/rovai-core/src/mission_schema.sql#L4-L17) gives the Mission its own ID, user-facing number, unique thread link and definition version. There is no need to synchronize two separate copies of the discussion.

A [Task](https://rovai.dev/docs/tasks.html) is narrower: who is responsible for a specific piece of work. Recording responsibility does not send a work request. The [recipient guide](https://rovai.dev/docs/collaboration.html) shows a lead, explicit participant selection and a visible continuation hint. Several recipients do not imply an execution order.

**What not to infer:** that team thread is not a private chat with each Actor. Rovai's [definition change handling](https://github.com/murray17/rovai-ai/blob/6f499664b2d6a9e5eea01eada991c705e286b7c1/docs/architecture/missions.md#L106-L111) tracks delivered versions but keeps only the latest title and description. That is weaker than being able to inspect exactly what a late result verified.

### 2. Kandev: the addressee and the workspace both survive a change of view

Goldfish asked who gets the next sentence. The [Office guide](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/public/office-tasks.md#L101-L109) says a mismatched destination keeps the draft. The [Go handler](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/apps/backend/internal/office/dashboard/handler_comments.go#L155-L225) checks the expected assignee and selected session when supplied, rather than silently redirecting. A [regression test](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/apps/backend/internal/office/dashboard/comment_reactivity_target_test.go) checks the recipient and session admitted to the run. The ordinary session guide offers [blank, initial prompt or selected summary](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/public/sessions-and-review.md#choose-starting-context) as distinct handoff choices.

A [worktree ownership decision](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/decisions/2026-08-08-task-owned-worktree-lifetime.md) describes the failure mode of deleting a session while the task still needs its files. **Zero attached sessions is not permission to clean up the work.**

Kandev's Office workflow has prescribed stages. Manager need not copy them. Also distinguish opening the Office workbench from [resuming a stopped workflow session](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/decisions/2026-09-18-session-open-resumes-conversation.md), which can consume capacity without sending a prompt. Their [task unification document](https://github.com/kdlbs/kandev/blob/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/docs/decisions/0004-task-model-unification.md) is a proposal, not proof of implementation.

### 3. Multica and Paperclip: who contributes, who remembers?

[Multica's trigger preview](https://www.multica.ai/docs/mentioning-agents#trigger-preview) shows who would work, why and who is unavailable. The user can exclude a target for one message. Replies can stay with a busy or offline recipient instead of falling back to somebody else. A note can stay passive. [Assignment](https://www.multica.ai/docs/assigning-issues) can be saved without starting work. Manager should borrow the preview, not automatic activation based on the presence of a name in prose.

[Paperclip's task-session schema](https://github.com/paperclipai/paperclip/blob/c5baa10ae6579a0066cde81570e3e41342882281/packages/db/src/schema/agent_task_sessions.ts#L16-L45) keys continuity by company, agent, adapter and task key. This is a concrete alternative to one giant context per Actor or one transcript read by every contributor. A session key alone is not an access policy.

### 4. Hermes: how a dormant participant starts working

[Hermes distinguishes a session-local delegation from durable Kanban work](https://github.com/NousResearch/hermes-agent/blob/37ed0a66f956e69c7d05689d7cdaa23feedd1cee/apps/docs/content/en/user-guide/features/kanban.md#L97-L139). A long-lived dispatcher can start a named worker from a ready card. A later worker gets the task's discussion. A [subscription](https://github.com/NousResearch/hermes-agent/blob/37ed0a66f956e69c7d05689d7cdaa23feedd1cee/apps/docs/content/en/user-guide/features/kanban.md#L1359-L1369) can notify, wake, or both. Some creation paths subscribe the origin to automatic wake-ups; Manager should keep that an explicit, bounded choice.

The [dispatcher code](https://github.com/NousResearch/hermes-agent/blob/37ed0a66f956e69c7d05689d7cdaa23feedd1cee/hermes_cli/kanban_db_dispatch.py#L1690-L1742) has global and per-profile limits and a default derived from total memory when known. A separate [live pressure check](https://github.com/NousResearch/hermes-agent/blob/37ed0a66f956e69c7d05689d7cdaa23feedd1cee/hermes_cli/kanban_db_dispatch.py#L2058-L2078) defers or throttles starts, but its sampler uses Linux `/proc`; unknown pressure adds no restriction. Cross-board accounting matters: five teams each allowing two runs is not necessarily a safe host limit.

## Useful controls, not substitutes

- [Agent of Empires](https://github.com/agent-of-empires/agent-of-empires#readme) and [Agent Deck](https://github.com/asheshgoplani/agent-deck#readme): one terminal, independent sessions, detach or return. A session switcher alone still asks the person which session owned the problem.
- [Microsoft Agensh](https://github.com/microsoft/agensh#overview): peers discover, claim, verify and share work without a central model. Closest to the collaboration principle, not the reopening experience.
- [OpenAI Symphony](https://github.com/openai/symphony/blob/be10a1b79df723d6d7612b5651c8522704dafb2e/SPEC.md#L47-L54): issue-driven execution, bounded concurrency and reconciliation. The reference spec centralizes scheduling and retries; a useful contrast to independent participation.
- [Claude Code agent teams](https://code.claude.com/docs/en/agent-teams#limitations): direct communication and shared task lists, but the documented team is session-scoped and the lead is fixed.

## The interaction to test in Manager

A person discusses two topics privately. They decide one is worth returning to. **Keep this on the Board** previews only the chosen intent. A shared goal receives a durable scoped reference, not a copy of the chat. The person opens that goal later and sees the same work regardless of who is online.

```text
Keep work running after the terminal closes                         #42
Verified: survives terminal disconnect.  Open: recovery after reboot.

Shared activity    Steward · Harness · Edda
Private reply to   Steward ▾                     No other Actor starts
> What did we learn about restart recovery?
```

A shared note, a private reply and an invitation to work are different actions, not three different destinations in the UI. Show the audience and execution effect before sending. If the recipient or access changes, keep the draft. If the desired outcome changes, show late findings against the intent they tested. The work is still there even when nobody is running.

Test this before adding another hierarchy: can a person return to #42, see why it remains open, ask a different partner, and predict exactly who will see the message and who will run? Use a mixed private conversation, a departed Actor and a delayed result. No disclosure of the other topic, automatic rerouting or unapproved execution is acceptable.
