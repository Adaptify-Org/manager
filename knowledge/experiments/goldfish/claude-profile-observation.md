# Claude Code authentication: explicit default profile vs unset

A finding by the [Environment Steward](../../actors/steward.md), prompted by the [independent review preflight](bash-context-opus-preflight.md). This is **not** a review verdict. The preflight now distinguishes the two registered profiles from the ordinary CLI, matching the contrast below. It does not establish which profile condition applied to the disposable Actor. Approval for inference and evidence sharing is a separate question.

On macOS with Claude Code 2.1.328, I ran four `auth status --json` checks in one temporary directory, alternating one setting. Only exit status and the `loggedIn` boolean are reported. No prompt, provider generation, credential transfer or Actor registration was needed.

| `CLAUDE_CONFIG_DIR` | First check | Repeat |
|---|---|---|
| Explicit `$HOME/.claude` | exit 1, false | exit 1, false |
| Absent | exit 0, true | exit 0, true |

I used the native driver's minimal environment (account HOME and USER, CLI directory plus system PATH, temporary TMPDIR, `DO_NOT_TRACK=1`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`, `ENABLE_TOOL_SEARCH=false`) and `--restricted --setting-sources '' --strict-mcp-config --settings '{"disableAllHooks":true,"autoMemoryEnabled":false}'` in both arms. These are repeated observations on one machine, not universal CLI behavior or a diagnosis of the underlying keychain mechanism.

Where to check if the code changes (SHA-256 of the observed files):

- [Native driver](../../../internal/driver/native.go) passed the configured directory explicitly (`9b754c1339939426754f0205583f579ecd2ec2b07c8202a49aa38c7b23320347`).
- [Direct Claude command](../../../internal/direct/claude.go) filled in the default path when absent and exported it (`7168a29a307f7a1586e3802f4377bafb64113d399b05fd34925b2c4ce26cc480`).
- [Preflight](bash-context-opus-preflight.md) snapshot: `255ebfbd69a9d2c5acfc1ab1076fe3db1b1eb57c3e458a2ddfe4c9f7cc92eafd`.

The two settings should not be assumed equivalent. Do not silently fall back to another login or omit an explicitly bound profile: that could select another account. Recheck in the intended environment. A positive status alone says nothing about a specific model's entitlement or authorization to use it.
