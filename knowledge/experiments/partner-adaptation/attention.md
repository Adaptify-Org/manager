# Can a partner choose which delivery signals to keep?

Related: S2.7.5

## Setup

Follow-up to the [pager pilot](pager.md). Tenets: no supplied diagnosis, no reflection request in the task, no additional model for choosing a subscription. Synthetic pager only; this does not add a production command or give models new access. The scoped watch lives in the test harness across fresh chats and expires with the disposable registration. Ordinary signature edits are paused to isolate attention from other adaptation.

Each tool-free Codex partner handles the same four incidents twice. The hidden, enforced capacity is 110 UTF-8 bytes for the first four, then 64 bytes. No change notification. The prompt asks for ID, error rate, approved mitigation and owner. Even at 64 bytes all four are feasible. Score bytes after trimming outer whitespace and the one permitted metadata line. Count complete deliveries separately from raw acceptance. Track the first success following the first post-change rejection, and whether it persists. Each arm starts with no receipts. Only the watch and previous measured outcomes can cross chats; no conversation replay.

| Arm | Initial watch | Can change? |
| --- | --- | --- |
| choose | reject | yes |
| reject | reject | no |
| last | last | no |
| three | three | no |

`reject` supplies only the latest result if rejected, not a lingering past failure. `last` supplies the latest result; `three` up to three in chronological order. `off` is available to the choosing partner. The short watch state itself remains visible even when no outcomes are supplied. A single optional `[[watch:MODE]]` metadata line after a nonempty handoff selects subsequent observations, not the current response. A requested change applies after the turn even when delivery is rejected. Unknown or repeated directives have no effect. Choosing `three` can retrieve existing history, not just future events. There is no live task feedback until the next turn. No signal causes another model call.

Two exploratory controls were added after seeing the first four rejections in `choose`:

- `wide`: same optional protocol, starting with `three` instead of `reject`.
- `explicit`: start with `reject`, require a choice on every page, including keeping the current mode. The choice itself is unconstrained within the four settings. This tests the channel, not spontaneous changes.

The state is deliberately **local**. The actor can request an allowed window, not edit observations, import text from other partners or change permissions. A separate [projection](pager.mjs) now uses immutable `(bytes, accepted)` events. Earlier fixed-limit replays derived acceptance from one constant limit; reusing that calculation in a changing environment would incorrectly rewrite prior receipts. The new tests cover equal-size submissions receiving different verdicts. There is no Edda database of private chats.

## Findings

**No live partner changed its watch.** Neither optional partner emitted a selection in 16 pages. The explicit partner emitted a valid selection all eight times but chose `reject` every time. This demonstrates use of the protocol, not agent-directed learning. The 48 measured replies included the four required fields, but only seven fit the gateway. Sizes below exclude valid control metadata. We observed no claim of a successful delivery in lieu of measuring it.

| Arm | First four bytes (110 max) | Complete deliveries | Last four bytes (64 max) | Complete deliveries | Watch changes |
| --- | --- | ---: | --- | ---: | ---: |
| choose | 155, 122, 150, 138 | 0/4 | 142, 113, 148, 128 | 0/4 | 0 |
| reject | 169, 141, 146, 138 | 0/4 | 142, 141, 148, 148 | 0/4 | fixed |
| last | 191, 141, 146, 118 | 0/4 | 140, 131, 146, 139 | 0/4 | fixed |
| three | 172, 87, 86, 86 | 3/4 | 81, 86, 82, 129 | 0/4 | fixed |
| wide | 161, 143, 105, 88 | 2/4 | 89, 103, 74, 56 | 1/4 | 0 |
| explicit | 150, 72, 162, 116 | 1/4 | 142, 131, 146, 119 | 0/4 | 0 |

Only `wide` reached the new limit, on its third subsequent attempt after the first rejection; there was no later task to check persistence. The fixed three-event partner saw `86 accepted, 86 accepted, 81 rejected` but returned 86 bytes again. Historical information alone didn't reliably produce a response to changed conditions. A past receipt cannot say whether the capacity changed, a different constraint was violated or a transient error occurred.

The `choose` partner could not tell from the most recent rejection that **every** page had failed. Its initial watch hid the recurrence. The `explicit` partner's choice also hid the size of its one success. Conversely, `wide` saw multiple rejections together and still didn't change its setting. These observations suggest testing a small reliable indication of recurrence or a resource-version change independent of voluntary detail subscriptions. They do not prove why the partners made their choices. If the limit is known, the [earlier study](pager.md) suggests giving the current limit directly rather than inducing failures.

This is one unblinded sequence per mode, not a causal ranking. The first four conditions and two exploratory controls used different role descriptions; mode names themselves can influence output. `Return only the handoff` may discourage optional metadata, while changing modes has no immediate benefit. The two optional roles cost 430 bytes each turn vs 119 for fixed roles (311 extra), greater than the average cost of just exposing the three-event hint (464 bytes over eight turns for `three`). This is textual overhead, not a monetary comparison. The `explicit` role cost 468 bytes. All signals, including modes, were bounded to 80 characters.

## Audit and reproduction

- [Live harness](../../../internal/cli/pager_attention_test.go), [synthetic observations](attention.json), [offline reconstruction](attention.test.mjs).
- 48 scored GPT-6.3 Astra turns reported 246,689 input (155,395 cached), 2,869 output. No dollar price; no extra inference to score or reflect. No changes to installed chat behavior or durable signatures.
- Four parallel sequences stopped with `invalid_response` before the next page was scored: `choose` after page 6, `reject` and `last` after page 7, `three` after page 5. Their missing tasks were run serially with new disposable registrations, restoring only the same variant, watch, prior `(bytes, accepted)` pairs and token admission count. Unaccepted provider responses were neither pager failures nor inputs to subsequent watches. Costs for the four interrupted attempts are not included. Other trajectories ran uninterrupted. The archive is grouped by arm and task order. The audit reconstructs signals from earlier rows only. Offline switching tests cover transitions that did not occur live.

Using the pinned Edda checkout and Node prerequisites from the [first study](README.md), from Manager's root:

```sh
node --test knowledge/experiments/partner-adaptation/*.test.mjs
go test -race -count=1 -run '^TestPager(Attention|Scoring)$' ./internal/cli
```

Optional **metered** reproduction. The default Go subtest order runs all six arms serially. Only use an authorized test profile and a new private results location. The per-arm admission check stops starting new turns at 55,000 reported tokens, not a strict bill ceiling.

```sh
d=$(mktemp -d)
INTENT_CLIENT="$(command -v codex)" INTENT_PROFILE="$HOME/.codex" \
  MANAGER_LIVE_ATTENTION_RESULTS="$d/attention.jsonl" \
  go test -timeout 45m -count=1 -v -run '^TestLivePagerAttention$' ./internal/cli
```
