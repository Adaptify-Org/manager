# Direct runtime replacement: GoHand inside Manager

S2.7.6. [Recorded outcomes](gohand.json) · [original comparison](terminal-comparison.md) · [runtime provenance and modifications](../../../third_party/gohand/README.manager.md).

The previous Manager TUI (`6b5605d9530504`) and the GoHand-backed candidate (`e732ffecb355fd`) ran alongside Freehand 0.1.5 on the same macOS host. This repeats the original loopback Chat Completions comparison. Each had a separate test HOME, keys, directory, AGENTS.md marker and label. The fixture chose commands, not a live model. Shell access was explicitly granted. The prompt was “Fix the fixture.” The exact names of shell tools varied by runtime. Both scripted writes were checked on disk. A successful answer without a file was not a pass.

| Observation | Freehand | Classic TUI | GoHand TUI |
|---|---|---|---|
| Tool result retained after `-c -p` | yes | yes | yes |
| Public progress and shell call in same response | yes | yes | yes |
| Two valid calls in one response wrote both files | yes | no | yes |
| Interactive launch included local AGENTS.md marker | yes | no | yes |
| Unchanged leading messages after the call, then after restarting | 2/2; 5/5 | 0/2; 0/4 | 2/2; 5/5 |

Calls are serialized. Matching prefixes do not guarantee cache hits. Manager and Freehand still use different prompt wording and shell implementations, and Manager did not make Freehand's third interactive request for a title. Manager preserves its own TUI, shell permission choices and storage. The UI fixture separately checked Markdown, progress displayed once, a fixed context meter, `/context full` without model requests, resizing from 96×26 to 38×11, `/quit` and `-c`.

**Live smoke test.** On the integration build before the `/help` label change, `gpt-6-luna` read a public randomized label and wrote a proof file in a disposable private Git copy. A second process used `-c`, returned the exact label `orchard-184749` without a shell call, and produced the same valid patch. No source changes. The final request reported 813 input tokens and zero cached. Three model requests across two turns. No inference about relative cost or full task quality.

**Repeatable tests.** `go test -race -count=1 -run 'TestGoHand|TestHarnessComposer' ./internal/direct ./internal/cli` exercises the host boundary, including pre-execution batch validation, project context, restore, cancellation, redirects, compaction, classic sessions, restricted shell and the screen. `make test-gohand` runs the separate vendored Go tests and vet with a temporary home. 542 named tests/subtests passed in 14 tested packages; 15 golden fixture files contain 41,696 rows, not independent end-to-end sessions. This is not the separate 375-session upstream executable comparison. The root `make verify` covers the embedded host integration, not the nested upstream module.

**Not equivalent:** the default adapter is for Chat Completions, not the upstream ChatGPT-login or Responses path. Manager restricts transcript edits, disables automatic summary calls unless explicitly enabled, and keeps previously saved sessions on their original runtime. This test does not establish parity for image input, mid-turn steering, undo, skill discovery, or the full Freehand UI.
