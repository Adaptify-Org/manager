# Let the agent manage its working context

**Policy:** Manager preserves evidence, enforces permissions, and reports costs. The agent chooses what to work with. No fixed occupancy ratio, mandatory summary, or extra model deciding what to discard.

## What the agent can do today

- **Keep the current replay.** For a related task, a stable prefix may be cheaper than rebuilding. Manager adds a short cache observation when reported and a conditional cost comparison when the model and rates are known. This is information, not an instruction.
- **Edit the working transcript.** In an eligible live shell, edit the temporary `$MANAGER_TRANSCRIPT` file: drop exchanges, remove results, or leave a one-line `[trimmed]` stub in place of an output. On ChatGPT and Gateway routes the same stub is written as `"trim"` on a group, which keeps its calls and replaces their results. On Claude Code, dropped exchanges stay listed by archive number (`omitted_exchanges`) after the retained ones. Each edit rewrites the provider cache, so trim rarely and in large batches. Agents are no longer told about the older `$MANAGER_NOTE` prose replacement (it still works for scripts and saved chats); prose belongs in the desk. `/context budget` reports the editing mode on the latest GoHand or Claude request. Only successful turns commit changes.
- **Use the desk if useful.** One optional, rewritable, per-chat note (`$MANAGER_DESK` in eligible live shells). No schema or checkpoint schedule. It is the only prose memory. Manager sends it after the saved exchanges, so rewriting it does not disturb their cached prefix: Claude Code receives it every turn, other routes when the copy in the replay is stale. Inspect it in Agent or `/desk`.
- **Search the archive.** In the same shells `$MANAGER_ARCHIVE` is a read-only JSONL copy of every completed exchange, including those dropped from the working replay. It is rebuilt per turn and never read back.
- **Switch models without starting over.** `/model` continues the chat. Across connections, whatever in the working view still matches a saved exchange travels as that exchange, with the desk; only the remainder becomes a quoted note. `/clear` starts fresh.
- **Recover evidence.** Look up original sources when granted, including through `history` on supported routes. Do not promise retrieval where unavailable. See the [offline coverage trial](../knowledge/experiments/working-context/budget.md).

## Cache routing

Manager reuses an opaque cache identifier within a chat, including tool follow-ups and saved resumes. A new chat, fork, or adoption gets a separate identifier. Independent Board events start with a fresh runtime. Cache routing never grants access to previous messages or tools, and it does not replace sending the working replay.

- Direct OpenAI Chat Completions and Responses use `prompt_cache_key`; Responses (including ChatGPT) also sends `session_id`.
- The configured local gateway gets per-chat session affinity. Recognized OpenAI model families also get a prompt cache key. OpenRouter uses session headers. Manager does not assume arbitrary compatible endpoints support OpenAI cache fields.
- Anthropic Messages keeps its native ephemeral cache controls. Claude Code manages its own cache and still runs without persistent native sessions. The desk instruction stays constant whether the note is empty or in use. Classic keeps changing status outside earlier tool pairs.

A stable key helps route matching prefixes; it does not force a cache hit. Check `/context budget` after comparable calls. A new or edited prefix, compaction, or cache expiry may produce a cold request. No extra quota checks or warm-up requests are made.

The chat composer shows **Last cached** when the provider supplies an input breakdown. **Low cache** (`! Cache` on narrow screens) appears after three consecutive measured working requests with at least 20,000 input tokens each and less than 50% cached. `/context budget` shows the count and exact token breakdown. This local warning clears on a smaller request, recovery, missing counters or a chat switch. It does not interrupt work, change the replay or measure subscription use. Claude Code uses main assistant messages, not aggregate turn totals.

## Cost hint, not a trigger

For observed input C and a hypothetical ready replay S = 20,000, compare a fully warm current prefix with one fresh cache write followed by hits. First strictly cheaper call = `floor((write/read − 1) × S / (C − S)) + 1`. An exact tie favors continuing. Only output common to both cancels. Effort changes how many tokens and calls a task may need; there is no fixed multiplier. `/context budget` reports requested effort and disclosed reasoning tokens within output. The calculator accepts separate output estimates: subtract any increase in per-call output cost from replay savings and add one-time reorientation to restart overhead. If the savings disappear, restarting may never pay back. The displayed cache percentage is the last observed hit share, not a forecast. A miss can warm a later request. No model-specific comparison on unknown rates, missing reads, zero hits, input at or below S, or unsupported tiers. A separate summary or re-reading evidence raises the cost. Cache rates are proxies for subscriptions and gateways, never included-quota predictions. `/context budget` explains the estimate. See the [calculator and rate sources](cache-or-restart.html) for other sizes, partial first hits and summarization cost.

GoHand appends its status after tool batches. Claude Code owns its loop: when a main assistant event reports model and individual input counters, Manager can supply a hint alongside a Bash result, never inside command output. Do not substitute aggregate turn totals. No quota polls, additional requests, restart tool, or change to automatic compaction settings.

## Replay boundaries

- **Responses / ChatGPT and Anthropic Messages:** the file lists groups as `{"items":[{"ref":"m1","preview":"..."}]}`. Keep a group by its current ref, drop it, move it, or substitute one or more `{"text":"..."}` records. Previews are clipped, not editable evidence. Refs only select current groups, not arbitrary archive entries. The original items supply the actual roles, native blocks, calls and paired results. User input from this submission, new follow-ups and the executing batch stay outside the file. The next request receives edits after the batch. Unknown or repeated refs, changed previews, and invented messages are rejected. An incomplete group disables the projection rather than splitting it. If the provider rejects the edited format, the existing last-good recovery path preserves completed actions and subsequent input.
- **Chat Completions:** the existing native JSON editor still accepts paired edits and labeled shorter tool results.
- **Claude Code:** the native loop cannot be replaced mid-call. The shell can stage a replay of completed exchanges as `{"items":[...],"note":"..."}`. Retain or reorder exact exchanges, omit observations or replace history with an assistant note. The current exchange is appended separately on success. Future executions use the resulting view, never a native session resume. The note is prior context, not a user request. Independent Board work is excluded. The 8 MiB input cap still applies.

No forced restart, account change, model switch or helper request is part of an edit. `/context` inspects the working view; `/context full` shows original exchanges; `/context restore` restores future replay, not filesystem changes. Restoring a long history can exceed provider limits. The desk remains independent. A mid-turn reload of a native Claude loop is not implemented.

## Adapter details and optional optimizations

| Route | What Manager controls | Optional replay optimization | Boundary |
| --- | --- | --- | --- |
| Claude Code | Completed Manager exchanges supplied to `runClaude`, plus Manager tool output | Build a bounded replay before launching the CLI. Keep the current user request separate and exact. | No rewriting the CLI's in-flight context. Do not equate aggregate turn usage with window occupancy. Check the existing 8 MiB input cap separately. |
| GoHand Chat Completions | Native messages and tool pairs, shell projections where granted | Apply the same retention policy at a safe batch boundary. Keep validated manual edits as an optional input. | Reject invented roles, altered tool calls and unmatched results. |
| GoHand Responses, including ChatGPT | Native input items, call IDs and provider-specific state | Select complete segments through the adapter. Use supported compaction or a reviewed fresh request if replay cannot be safely shortened. | Preserve dependent reasoning and tool items together. Never turn on the Chat Completions editor by changing a protocol check. |
| GoHand Anthropic Messages | Ordered message content blocks | Keep tool-use/result groups, role ordering and required signed blocks intact. | Do not edit signed content. Validate against native fixtures before enabling writes. |
| Classic and limited chat | Manager's replay view | Reuse the existing fold/note mechanism where supported. Provide manual restore without requiring tools. | No new grants. No hidden helper model. |

Provider support means **the actual adapter accepts the replay**, not that the model belongs to a particular family. An unknown adapter starts in observe-only mode. Avoid multiple compaction owners: coordinate with GoHand's existing threshold and emergency fallback; native client internals remain the client's responsibility.

## Release gates for new editing routes

Compare full replay, agent edits and fresh execution on the same long task. Check retained corrections, changed sources, tool pairing, no repeated side effects, restore, pending messages, latency, cache loss and total usage including retrieval. Require explicit access to recover material. Keep independent Board events, isolated Actor replies and Personal Manager histories separate. Do not enable a route just because it accepts a request once.

## Implementation

All routes are driven through one interface, `replay` in `internal/direct/replay.go`. It has three implementations: messages (`openai-chat`), group references (`openai-responses`, `chatgpt`, `anthropic`) and completed exchanges (`claude-code`). Each owns its prompt text, working file, edit timing and Desk delivery; `kindOf` is the only place a protocol is mapped to a mechanism.

On Claude Code the rebuilt input is sent as one text block per saved exchange, followed by a block for what changes each turn (omitted list, desk, request). The last saved exchange carries a one-hour cache marker, so the next turn reuses everything before it; without the marker the first request of every turn was uncached. If the provider rejects the marker before any tool has run, the request is retried once without it.
