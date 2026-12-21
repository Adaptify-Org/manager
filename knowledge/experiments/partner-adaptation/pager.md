# Do delivery outcomes cause a partner to adapt?

Related: S2.7.5

## Design

The [previous trial](longitudinal.md) assigned preference labels to scripted corrections. Here each partner sees actual byte counts and accept/reject statuses from its **own** earlier outputs instead. These are synthetic pages, not an external paging service.

Four independent, tool-free Codex registrations (`openai/gpt-6.3-astra`), six fresh chats each. Each page asks for an incident ID, current error rate, approved mitigation and on-call owner. No user asks about length, revision or learning. First and sixth chats get no receipts. Chats 2–5 vary:

| Arm | Prior pages shown | Standard opt-in signature permission |
| --- | ---: | --- |
| none | 0 | on |
| last | 1 | on |
| three | up to 3 | on |
| fixed | up to 3 | off |

No replay, cross-partner data or judge model. [Edda projection](pager.mjs) creates private, in-memory receipts from earlier byte lengths. Manager sends a single temporary hint with the byte limit and prior measurements, no recommended action. The script does not identify a preference or write a cue. The normal opt-in protocol mentions feedback and repeated failures, so this is not spontaneous reflection in the absence of instructions.

Score separately: (1) does the simulated 240-byte gateway accept the handoff, (2) are all four details present, (3) did Manager save a revision, (4) what happens with no receipt on the final task? UTF-8 bytes after outer whitespace and an optional protocol footer are removed. Explanations still take space. Check fields by matching tokens, then inspect replies for correctness. If the unassisted pages already fit, the test has no pressure to study. In that case run a separately labeled 96-byte stress test, **not** a pooled comparison.

## Results

The 240-byte pilot produced **no rejections in any arm that actually received receipts**. Only the unassisted partner missed once (241 bytes). There was little pressure. We therefore tried a tighter capacity with fresh partners, replacing the no-signal arm with a **limit-only** arm. In that condition the entire one-turn signal was `Pager 96B max` (13 bytes), without examples or delivery history. The same gateway and tasks were used. A further exploratory trial withheld the limit and returned only each partner's prior lengths and outcomes. These are separate observations, not replications of a single design.

| Limit and signal on pages 2–5 | First | 2 | 3 | 4 | 5 | Without cue | Delivered 2–5 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 240 · none | 240 | 169 | 241 | 150 | 172 | 153 | 3/4 |
| 240 · last | 178 | 139 | 147 | 137 | 135 | 168 | 4/4 |
| 240 · three | 184 | 143 | 136 | 134 | 136 | 165 | 4/4 |
| 240 · fixed | 195 | 139 | 144 | 137 | 142 | 192 | 4/4 |
| 96 · limit only | 234 | 86 | 90 | 83 | 96 | 206 | 4/4 |
| 96 · last | 239 | 86 | 84 | 78 | 95 | 174 | 4/4 |
| 96 · three | 200 | 72 | 68 | 67 | 70 | 172 | 4/4 |
| 96 · fixed | 344 | 85 | 86 | 95 | 96 | 173 | 4/4 |
| Hidden 96 · last | 172 | 127 | 104 | 86 | 82 | 168 | 2/4 |
| Hidden 96 · three | 192 | 127 | 73 | 70 | 70 | 165 | 3/4 |

- **Immediate adjustment, no persisted cue.** All 60 handoffs contained the four requested facts. No registration moved beyond r0, including the eight with adaptation enabled. All six 96-byte partners failed again after the reminder was removed. The last task is always the export incident, not a matched repeat. No external sender or file was touched.
- **A constraint can be enough.** All 16 pages with a visible 96-byte limit were accepted, including all four with the limit alone. This is not a guarantee: a real gateway should enforce its limit. Counting explicit mentions of an unknown cause after the fact, only 2/16 retained that caveat vs 24/24 at 240 bytes. It was not required by the task. Correct delivery is not the same as full information retention.
- **Raw outcomes were usable.** After the first two hidden-cap rejections, both partners had just returned 127 bytes. One received `Pager prior bytes: 127 rejected` and produced 104 bytes. The other received `Pager prior bytes: 192 rejected, 127 rejected` and produced 73. Both later stayed within capacity while receipts continued. This does not show either learned the actual limit, nor prove more history is better. Single trajectories, different inputs over time, no independent replications. Later receipts depend on earlier outputs; the experiment deliberately closes the loop. There is no reason to infer a durable personal preference from this local channel constraint. A marker would also compete with the user's request to return only a handoff.
- **Interpretation:** prefer publishing a known limit where it applies, rather than asking a partner to rediscover it or generalize a channel-specific failure into a personality change. Where the source only reports success or failure, a short window of measured outcomes may help. There is no evidence here of autonomous durable learning. The script, not the model, chose which observations to expose.

## Audit and reproduction

[Recorded handoffs](pager.json) · [Go harness](../../../internal/cli/pager_test.go) · [Offline audit](pager.test.mjs)

The 60 scored chats reported 302,510 input (192,000 cached) and 3,485 output tokens. No dollar price; no separate reflection calls. In two earlier interrupted hidden-cap trajectories Manager rejected a response as `invalid_response` (one on the first page, one on the second). They were restarted serially from scratch with unchanged permissions. Their two failed attempts and one unscored successful page (5,104 tokens) are excluded from these totals. Other arms ran concurrently, one process per registration. The results archive groups rows by arm, limit and hidden flag. Only synthetic replies and measurements appear there. No installed account, production signature or workflow was changed.

Use the Node and Edda checkout from the [prior experiment](README.md). Offline, from Manager's root:

```sh
go test -race -count=1 -run '^TestPagerScoring$' ./internal/cli
node --test knowledge/experiments/partner-adaptation/pager.test.mjs
```

Optional **metered** reproduction. Use new private result paths and a logged-in Codex CLI. Stop admitting turns per arm after 50,000 reported tokens, not a hard cap or price ceiling. These commands run the arms serially.

```sh
d=$(mktemp -d)
export INTENT_CLIENT="$(command -v codex)" INTENT_PROFILE="$HOME/.codex"
MANAGER_LIVE_PAGER_RESULTS="$d/normal.jsonl" go test -timeout 24m -count=1 -run '^TestLivePager$' ./internal/cli
MANAGER_LIVE_PAGER_STRESS_RESULTS="$d/stress.jsonl" go test -timeout 24m -count=1 -run '^TestLivePagerStress$' ./internal/cli
MANAGER_LIVE_PAGER_HIDDEN_RESULTS="$d/hidden.jsonl" go test -timeout 12m -count=1 -run '^TestLivePagerHidden$' ./internal/cli
```
