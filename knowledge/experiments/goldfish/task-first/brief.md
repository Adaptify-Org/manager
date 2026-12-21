# Independent decision review · What should a person open in Manager?

Manager is a local terminal environment for independent engineering Actors.
The person wants to return to the outcome they care about, not remember the
terminal, worker, model or session. They want opening work to feel almost
like continuing a conversation. They may also want a particular partner's
judgment. Exploration should not require filling in a ticket. Several
objectives can coexist, including long-lived responsibilities. A participant
can question assumptions and contribute without being a subordinate.

## Candidate, not a decision

Make **Task** the primary persistent unit of work. Open it from the Board,
see intent, current state, conversation, contributors, related work, links
to environments, decisions and evidence, then type naturally. A Task might
start from a sentence or emerge from a chat. An Actor can contribute to
many Tasks and a Task can have many contributors. An execution is an attempt,
not the work itself. Could use one recursive unit for goals and subtasks,
with cross-links. Keep private exchanges private. Alternatives include
extending the existing goal, joining existing records without a new object,
keeping conversations primary, or something else. No schema has been chosen.

## Selected current implementation facts (working tree, not production metrics)

- Private cards have local integer IDs, editable text and state, one optional
  session/turn bookmark and a handoff status. A revision protects edits. Enter
  focuses the card and copies text into a draft; it does not switch sessions
  or send. Sharing presents an explicit review, then publishes one line as
  a workspace goal. The UI shows the returned goal ID but does not store it
  on the card. One-shot handoffs separately put a status on the card; the
  response is in the terminal. (`internal/direct/tasks.go`,
  `internal/cli/center_tasks.go`)
- The workspace Board already has goals with IDs, author, optional parent,
  scope, open/parked/done state, at most one live holder, and the last four
  evidence marks per goal. Up to 32 goals; a finished leaf can be forgotten.
  A matching non-done proposal by the same author/runner with the same scope,
  parent and text returns the existing ID. An operator controls completion;
  a claim ends independently. Multiple Actors can contribute to the Board.
  Questions and answers have their own need ID; opening a need clears the
  goal ID. (`internal/board/goals.go`, `needs.go`, `board.go`)
- Saved chats are privately bound to a workspace, connection, model and
  session. An Actor window also pins an Actor and Board address. A session
  can span topics. A Board invitation can elicit an answer from a peer in
  a separate context. Opted-in continuation uses the originating Actor's
  own session, not a task-specific context. A private card, a Board goal and
  a runtime request ID are different records. (`internal/direct/session.go`,
  `library.go`, `internal/cli/actor.go`, `runtime/participation.go`, `task.go`)
- Shared work should remain discoverable without replaying personal chats.
  Different Actors may have different access to tools, files and evidence.
  Opening, linking or reading work is not consent to publish, start a model,
  spend, attach a shell, retry or delegate. The runtime enforces authority.
  No central model should have to organize everyone's work.

## Stress case

A person discusses two unrelated outcomes in one private conversation, then
shares just one. Two Actors contribute conflicting evidence. The first leaves;
a new one joins; an old attempt returns after the person changes the desired
outcome. The next day the person opens the work and types one sentence.
What can they see, who receives it, and what must never happen?

Review the decision, not the implementation. Challenge the framing. Give a
verdict, the strongest objection to your own recommendation, the smallest
useful behavior worth testing, and a cheap test that could make you reject it.
Do not assume the names of existing types dictate the best user experience.
