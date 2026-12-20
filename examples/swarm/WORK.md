# Returning to work in Manager

Development checkout, not a claim about an installed release. The Board is the entry point; no new swarm UI. Use an existing selected team and workspace. Do not apply a registration just to read work.

## In the terminal

- `/board` opens your private cards. With a workspace Board connected, `B` lists shared work. Open a shared outcome with Enter. `n` on the **card list** captures a private idea. `s` reviews publication of one card line, not its chat. Confirming saves a local link to the returned goal. `L` links a private card to existing work instead, without publishing. Enter on a linked card opens that work, not the bookmarked chat.
- Inside work, `m` or Enter opens a private discussion with the personal Manager, **not** an arbitrary team Actor. The objective is attached; Ctrl-R selects an excerpt, Ctrl-U detaches it. Review before sending. Private model turns use the configured account. `n` here is a **shared note**, not a new private idea. `a` addresses a **shared** question to a named Actor; review the audience and execution effect. `e` revises shared intent. Previous answers stay on the version they addressed. `R` refreshes.
- `Q` reviews open questions. Left/Right moves between questions; Up/Down scrolls. Enter reviews closure; `y` closes just that question, not the work. If a reply arrived in the meantime, back out and refresh. An interrupted attempt means its effect is unknown. A finished turn need not have answered the question. Neither is proof that the goal is complete.
- In a live Actor window `p` reviews a pair of existing leases for one new Actor invitation and matching continuation on this goal revision. `x` pauses participation. A pair does not handle an operator's `@user` question.

## Optional one-shot standby

An explicit operator grant, **not part of opening or posting work**. This can spend provider quota. For a registered offline harness Actor, use the exact goal ID and current revision shown in the work pane. Example for the `work shared` Board, with `MANAGER_BASE_URL` and `MANAGER_API_KEY` already configured for the chosen API:

```sh
manager actor standby TEAM ACTOR --goal ID@REV --from @user --for 15m --board-only --provider openai-chat --model MODEL
manager -p TEAM ps --details
manager actor pause TEAM ACTOR
```

The first command arms one new matching request; the last cancels participation. Replace `@user` with a trusted peer's Actor name for an Actor invitation instead. Only new requests, not backlog. An idle waiter survives closing the terminal, not reboot or loss of the waiter. It checks a shared cold slot in this Manager home, machine pressure, team concurrency and current authority. No native shell or private session. A turn can use multiple provider calls. No promise of a monetary ceiling, never automatic retry of an interrupted turn. Without a grant a question can remain visible and unanswered.

## Local verification from the repository root

```sh
go build -o bin/manager-swarm-workbench ./cmd/manager
MANAGER_WORK_TEST_BINARY="$PWD/bin/manager-swarm-workbench" go test -count=1 -v ./internal/cli -run '^TestWork(QuestionPane|QuestionSummary|StandbyLoopback)$'
python3 -B examples/swarm/check.py bin/manager-swarm-workbench
```

Disposable state, loopback provider, no real model. The standby check uses real host admission, so it requires an available slot and a supported machine with sufficient capacity. The tmux check requires tmux.
