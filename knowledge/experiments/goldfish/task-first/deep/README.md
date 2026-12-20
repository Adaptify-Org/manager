# What should I open tomorrow? The work, not the worker

**Steward recommendation · 20 December 2026 · study, not a deployment.** [Five-system source audit](sources.md) · [Local results](comparison.txt) · [Six fresh-peer replies](peer-check.md) · [Design review](interaction-opus.md) · [Runtime review](runtime-opus.md) · [Plan](plan.md)

**Keep one openable entry on the Board.** Let the person call it a task, give it the continuity of a mission, and use the existing scoped goal for its shared identity. Do not require a separate Mission → Task hierarchy. A short question may stay in private chat forever. Promote only the intended outcome when it becomes worth returning to. Create another entry only if part of the work deserves to be reopened or completed independently.

## Try returning tomorrow

```sh
python3 -B knowledge/experiments/goldfish/task-first/deep/try_board.py
```

[Offline terminal mock](try_board.py), fictional data. No live Board, tools, network, disk-backed drafts or model. `--demo` prints scripted screens. Type `/to edda`, then `Does that settle it?`, then `/leave edda` and `/send`. The recipient disappears after preview. No one gets the message. Switch to `/note` or `/ask harness`: neither should contain the private draft. Return to `/to edda` and find it still there. `/quit` discards the demo. These commands illustrate choices, **not** a proposed second Manager command system.

```text
Board / #42  Keep work running                                       OPEN
Now      r2  Recover after a machine reboot.       No checks shown for r2.
Success      Jobs without permission stay queued; no worker starts.
Earlier  r1  Survive a terminal disconnect.        Findings disagree.
             Steward: pass, reported late.  Harness: fail.
             Follow-up interrupted. Effect unknown. No retry scheduled.

Private · Steward unavailable · Draft only · Nobody receives or runs
> Does that settle it?
```

The answer in this example is **no**. Even a conclusive r1 test would not establish r2. Manager can show that distinction without a model. It should not manufacture a conversational answer or spend a turn merely because a draft ends in `?`.

## What the real runtime showed

I used disposable registrations created from [the swarm example](../../../../../examples/swarm/compose.yaml) and real Manager Board, lease and admission code, on the modified `9dbb6d9` checkout. [Test fixture](board_test.go) · [temporary build variants](compare.py) · [race-enabled output](comparison.txt). The variants are compiler overlays, not source edits or installed features.

**1. Two goals can silently share one question.** The same Actor took one goal, asked Edda “Can you verify this?”, released the goal, took a second and asked the same thing. Both addressed invitations used the same scope and runner. [Current code](../../../../../internal/board/needs.go#L47-L73) clears the goal ID and deduplicates on recipient, author, runner, scope and text. Edda was offline and never started. Separately, a fresh peer with a grant received only its [selected thread](../../../../../runtime/board.go#L169-L198), not the goal behind “this.”

| Build | Distinct questions across two goals | ID in invited view | Objective in invited view | Other goal or finding in invited view |
|---|---:|---|---|---|
| Current | 1 | No | No | No |
| Link the held goal | 2 | Yes | No | No |
| Link + selected objective | 2 | Yes | Yes | No |

The two variant builds also kept same-goal repeat submissions together, preserved the original goal on an answer made while holding a different goal, blocked forgetting a goal with an open question, and resolved only the intended thread. All 13 existing Board tests passed in all three builds. Passing the baseline probe **records** the collision, not approval of it. Neither variant handles intent revisions or independent submissions of identical text within one goal. The selected-objective variant reads today's non-editable goal; a future editable goal requires an immutable version, not a latest-text lookup.

**2. A correct pointer and a useful question solve different problems.** In [six isolated Opus calls](peer-check.md) the two ID-only cases requested missing context. Adding the objective gave one concrete check out of two; “recover” still lacked a success condition. With one checkable condition directly in each ordinary invitation, both named a concrete check. No reviewer ran the work. Several replies mistook a filtered read for the whole Board. Show “selected context; other records omitted.” Do not make the user fill out a form or give a new partner an entire history. These are diagnostic examples, not evidence of average quality or human preference.

**3. Capacity is not permission.** Using [the paired-exchange API](../../../../../runtime/exchange.go), the two occupied team slots deferred a peer turn without consuming it. Freeing one slot allowed one Board-only reply and one matching continuation. A prior invitation and an unrelated write were excluded. Replacing the peer between review and confirmation invalidated the preview. The [existing local-provider CLI fixture](../../../../../examples/swarm/check.py) also passed manual and detached paths, including private-context separation, terminal hangup and no replay after restart. These are tests of already opened Actors, not automatic activation of offline ones.

**4. An interrupted attempt is not evidence that nothing happened.** A subprocess exited abruptly after [admission and debit](../../../../../runtime/participation.go#L151-L206), either before or after a simulated effect (a marker written to its parent, never to Manager). Both recovered as `exited/interrupted`, with an open question and no second admission even after a new lease and a fresh one-turn grant. The parent observed zero effects in one case and one in the other. Recover a saved message or an unspent request; do not silently repeat a consumed action. No claim of provider exactly-once behavior.

**5. A paired grant can be left behind.** [Normal close](../../../../../runtime/client.go#L76-L95) revokes both halves. On abrupt peer exit, [passive status](../../../../../runtime/plan.go#L90-L112) and [committed recovery](../../../../../runtime/process.go#L142-L170) clear only the dead half. The surviving Actor displayed a stale grant and refused a fresh review until paused. The replacement did **not** inherit authority. A separate recovery-only overlay used the existing reciprocal pin check before finishing the dead process. Both status paths cleared, a fresh review was possible, and a third Actor's unrelated two-turn grant remained intact. This is a demonstrated recovery problem in the development API, not an observed live incident. The overlay addresses new exits, not repairing existing historical state.

## What I would build, in order

1. **Keep the reference.** After explicit publication, save the scoped Board reference and returned goal ID on the [private card](../../../../../internal/direct/tasks.go); [today's UI](../../../../../internal/cli/center_tasks.go#L429-L455) only displays it. If the private write fails, say “published, link not saved” and offer to relink by ID rather than republishing. On open, revalidate registration, membership and address using the [pinned boundary](../../../../../runtime/inbox.go#L112-L130) and [passive snapshot](../../../../../runtime/board.go#L251). Revoked or missing means unavailable, not a search by title. A card edit is not a shared edit.
2. **Preserve exactly what was asked.** In the Board, keep the goal ID and the version of the intended outcome, an optional success condition, and explicit questions tied to that version. A distinct submit action gets a new identity; recover the same submission only with the same bindings and content. Legacy unlinked questions stay unlinked. Do not infer the destination merely from the Actor's current claim outside the narrow experiment. Distinguish renaming a display label from changing acceptance. Record late evidence against its original version. A new interpretation must cite the original, not rewrite it. Preserve disputes and decisions beyond the [four-mark window and 32-goal cap](../../../../../internal/board/goals.go#L12-L29) before promising an archive. Edda can resolve authorized references; Manager need not judge truth.
3. **One composer, explicit audience and effect.** A private reply resumes only the same person's authorized same-work, same-partner context. Never adopt the mixed source chat. A shared note publishes but starts nobody. A shared request is readable on the Board but addresses a named partner; any wake and return turn require matching grants. Preview the actual excerpt and limits, recheck at commit and at dispatch, and keep drafts separate if anything changes. A holder, contributor and next recipient are not interchangeable. Do not treat a Board-only investigation as permission to run tests or modify files.
4. **Separate waiting from spending.** Fix paired recovery before exposing it in `/board`. Existing [listening](../../../../../runtime/participation.go#L57-L92) is live-lease-only. For future offline work, use a distinct, expiring operator-approved activation policy bound to actor identity, registration, workspace, work revision, allowed requester, provider, tools and budget. A peer can request, not mint, that authority. Start with one headless Board-only turn; no private login adoption, native shell, automatic follow-up or inherited lease permission. Recheck access, reserve host capacity across teams, then recheck team/Actor limits and consume the grant before execution; release unused reservations on failure. Wait visibly on busy or missing required signals. One turn can involve multiple provider calls. [Current harness admission](../../../../../runtime/harness.go#L49-L66) rejects team token, cost or duration budgets it cannot enforce. A limit on turns is not a dollar cap. No cold launch until those controls are enforceable for the chosen policy.

## Where I overruled the reviewers

- [Interaction review](interaction-opus.md): the claimed current leak to C and automatic verification of changed intent are **not established**. [Invitations clear history](../../../../../internal/direct/engine.go#L325-L365); [continuation checks the original session and runner](../../../../../runtime/participation.go#L105-L130). Private card revision is not goal revision. Today's Board has no proposed revision-verification path. Keep these as future failure tests. A Mission need not imply cascading deletion, nor a child implicit permissions.
- [Runtime review](runtime-opus.md): a newly joined bystander should not by itself transfer or revoke another pair's authority. Recheck relevant identity and authorization changes. Recovering a known persisted submission is different from retrying a possibly executed side effect. Independent review is useful when warranted; don't turn it into compulsory ceremony or a truth rule.

## Reproduction and limits

```sh
study=knowledge/experiments/goldfish/task-first/deep
python3 -B "$study/try_board.py" --check
GOFLAGS=-race python3 -B "$study/compare.py"
python3 -B "$study/sql_probe.py"  # contacts GitHub for three pinned files; in-memory SQLite
```

The Go probes require this working tree, its Go dependencies and the `workstudy` build tag (set by the script). The overlay refuses mismatched source patterns. `compare.py` does not use a model or a live registration. Ten selected existing Manager tests and both local fixture scenarios also passed outside the overlays. This is not a full release test, an actual machine reboot, a human navigation study, or a test of long-term evidence retention. The [original proposed user and blind continuity trials](../README.md) remain open.

Two independent design reviews used the [same scenario](scenario.md) plus [interaction](interaction-brief.md) or [runtime](runtime-brief.md) observations. Six additional calls saw synthetic reads only. Fresh restricted, tool-free Claude Opus 5.5 sessions; all eight input digests verified. CLI estimates total **USD 0.190052**, not a bill. No changes to the installed Manager, live registrations, live participation or production packages in this study.
