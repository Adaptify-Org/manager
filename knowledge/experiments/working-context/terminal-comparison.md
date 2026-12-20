# Freehand and Manager: same task, same interface to the model

[Recorded screen rows, message order, observed file changes and first decisions](terminal-comparison.json). Related: S2.7.6. In the data, `Installed` means the pre-update binary (`c23535902def2f`), `Candidate` the full-screen build (comparison `d6f56fc053791b`, acceptance build `6b5605d9530504` with UI-only refinements). Freehand was 0.1.5. This compares the OpenAI-compatible Chat Completions path, not Freehand's Responses/ChatGPT backend, and not Manager's registered Actor chat.

## Controlled execution

A loopback provider supplied the same decisions to all three binaries, adapting only the registered shell name (`bash` or `shell`). Separate temporary homes and work directories; no existing credentials or histories. Each directory contained a public label and a harmless AGENTS.md marker. The command read the label and wrote a result file. The final text alone was not counted as success: the file had to exist with the exact bytes `fixed` plus newline. No real model generated these commands. The provider supplied synthetic counters to check the display, **not** to measure cost.

| Test | Freehand | Old Manager | TUI build |
|---|---|---|---|
| `-p` single command, then `-c -p` after process exit | File and prior tool result | Same | Same |
| Progress text and command in one response | Executed | Rejected, no file | Executed |
| Two calls in one response | Both executed | Neither | Neither |
| Trusted project marker in first interactive request | Yes | No | No |
| Interactive progress + command, 96 × 26 | Progress, command summary, final, elapsed time | Printed partial progress, then failed | Progress, Markdown final, input meter on row 26 |

The two-call test deliberately sent a batch despite Manager requesting single calls. Freehand accepted both; this does not demonstrate concurrent execution. Freehand made a third interactive request for a conversation title. Manager did not. The TUI acceptance run also verified `/context full`, a 38 × 11 resize, `/quit` and `-c` without a new model call. Freehand's trust prompt gates project guidance; Manager's gates live shell execution. They are not equivalent security decisions.

**Message order.** Freehand led with a stable system prompt and a user message including environment and project context. After the tool it appended a user-role `[harness]` status note. Old Manager appended a user-role block of observations even on the first request. The TUI build placed metadata in a system message immediately before the current prompt and left tool results last. It is incorrect to say that Freehand never sends user-role status notes. In the short scripted headless run, consecutive requests retained 2/2 then 5/5 previous messages as an identical prefix in Freehand, 1/2 then 3/4 in old Manager, and 0/2 then 0/4 in the TUI build. This measures exact leading **messages**, not cached tokens. The TUI meter changes the metadata; older completed exchanges can still be reused on longer threads.

## Controlled first decision with a real model

Replayed each captured interactive format through the same `gpt-6-luna` Chat Completions gateway. Normalized temporary paths, removed the project marker, supplied a synthetic prior turn and meter, and rotated request order. No commands were executed. User: “The context token line in the CLI scrolls away. I want it to stay at the bottom of the terminal.” Prior reply: “The context line should stay pinned below the input while the conversation scrolls.” Follow-up: “you should fix it”. The historical meter is fixture text, not a usage result.

| Format | Progress alongside command | Input tokens per call |
|---|---:|---:|
| Freehand | 3/3 | 975 |
| Old Manager | 0/3 | 375 |
| TUI build | 3/3 | 420 |
| Old Manager with TUI tool description only | 2/3 | 407 |
| TUI build with old tool description only | 0/3 | 388 |

All 15 first decisions began with listing the directory, sometimes with a search. The tool description changed the likelihood of progress in these samples. Separately, old Manager rejected a mixed response even if the model produced one. We did **not** reproduce the specific mistaken clarification, measure whole-task quality or establish that a message role caused it. These are small, short, possibly correlated samples. All 15 reported zero cached tokens. They cannot establish a relative price or long-context cache efficiency.
