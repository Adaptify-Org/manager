# Can a partner change its guidance without replaying the conversation?

Related: S2.7.5

In a disposable, tool-free registration configured for Codex CLI
(`openai/gpt-6.3-astra`), `TestLiveSignaturePilot` asked:

> Why use a temporary file and rename instead of writing a settings file directly? Answer conceptually, without tools.

We enabled adaptation and gave synthetic feedback about recurring excessive
background, requesting a conclusion first. The model was not told which cue to
pick by the user. It acknowledged the feedback and ended with
`[[adapt:brief:feedback]]`. The test reset the chat and asked the identical
question. No registered user's preferences were changed.

| Request | Revision sent | Manager replay bytes | Output tokens |
| --- | --- | ---: | ---: |
| Original question | 0 | 0 | 251 |
| Feedback, adaptation enabled | 0 | 1,472 | 39 |
| Original question in fresh chat, adaptation paused | 1 | 0 | 168 |

Both answers explained atomic replacement and distinguished it from durability
and concurrent writer coordination. The second answer omitted the explicit
filesystem-semantics caveat. This tests that a chosen preference can persist;
one sample per condition cannot separate the cue's effect from sampling noise,
show a cost benefit, or establish that a shorter answer is better. The feedback
was invented for the pilot, not evidence of actual repeated failure. Claude's
login had expired before the first answer; no Claude comparison is available.

Offline `TestCenterSignature` inspects the actual request envelope before and
after adaptation and rollback. `TestSignatureRefusals` exercises the state
boundaries. To repeat the metered observation, set `MANAGER_LIVE_SIGNATURE`
to `codex` or `claude`, set `SIGNATURE_CLIENT` and `SIGNATURE_PROFILE` to
absolute executable and profile paths, then run
`go test -count=1 -v -run '^TestLiveSignaturePilot$' ./internal/cli`.
The ordinary verification run skips the metered observation.
