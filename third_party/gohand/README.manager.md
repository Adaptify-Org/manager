# GoHand runtime embedded in Manager

Source: [SARTHAK2511/GoHand at 133fd0c](https://github.com/SARTHAK2511/GoHand/tree/133fd0cf22dd57edc19695a1a834663ecbfea40e),
MIT, derived from Microsoft Freehand `67a9683`. See [LICENSE](LICENSE),
[upstream notices](THIRD_PARTY_NOTICES.md) and [binary notices](../../packaging/THIRD_PARTY_NOTICES).
The retrieved commit tarball SHA-256 was
`c4f7348c30e368d4709f50105ba66f5957b11515aef2456e9b58d411526dd853`.

The local module contains the upstream runtime packages and Go tests, not the
CLI/benchmarks. Its module path is preserved so upstream internal imports work;
the root go.mod replaces that path with this directory. The go directive was
lowered from 1.27 to Manager's 1.25 after building/testing. No new external
runtime dependency. `host.go` exposes the runtime; `plan.go` wraps the OAuth store for explicit Manager sign-in.

`internal/loop/host.go` constructs a fresh Agent for one transaction from
Manager's completed session snapshot. It uses upstream `Agent.Submit`,
`runTurn`, Chat Completions transport, progress, status, accounting, tool call
correlation, compaction and transcript reload. It never uses the standalone
runner, untrusted config, external authentication, hooks or upstream process
launcher. `internal/loop/{agent,interactive}.go` have host checks for the
provider key, shell dispatch, transcript archive, usage, pricing and opt-in
compaction. `internal/loop/edit.go` validates shell-proposed edits. Manager
passes the authorized shell and retains the original history separately.
An optional `Host.ActorStatus` callback adds a zero-argument `actor_status`
tool with its own dispatch, separate from shell execution and edits.
Loop state, traces and journals are staged under a private temporary directory
and removed at turn end. Only a successful turn is eligible for session save.
`internal/providers/chat/{send,stream}.go` bound response sizes, disallow
redirects, require complete tool batches and preserve unknown cache counters.
The host also exposes explicitly configured Responses and Anthropic Messages
API-key transports, without implicit local image reads, redirects or login
fallback. Native projections remain read-only to shell tools on those two
protocols. The host may opt into per-attempt diagnostics and pass an explicit effort
level. Only a transient pre-stream HTTP 503 permits one bounded provider retry;
no shell action is repeated by the retry. `Host.Pending` feeds queued input between calls, not into an
already running HTTP response. GoHand handles emergency context reduction
when context editing is enabled; rolling compaction remains opt-in.

Manager's explicit ChatGPT mode passes an account-bound credential callback
only to OpenAI Responses at the fixed API root. The embedded flow uses a
Manager registration and private store, not the standalone auth home. OAuth
requests reject redirects, revocation stays on the issuer, and file writes
use private temporary files. See the [runbook](../../examples/harness/README.md#use-a-chatgpt-plan-directly).

Run `make test-gohand` at the Manager root. This is a separate module; root
`go test ./...` covers Manager's embedded integration tests, not the upstream
package suites. The target uses a temporary HOME and a minimal environment;
fixture tests need Bash and Python 3 (for the offline fake Copilot bridge).
`internal/golden` decompresses the original vectors stored losslessly under
`parity/golden/`. `internal/bashtool/bashtool_test.go` normalizes temporary
paths and targets only its own child instead of using process-name cleanup.
These are the upstream Go/golden tests, **not** their standalone differential
CLI suite or Python runtime suite. See the [Manager comparison](../../knowledge/experiments/working-context/gohand.md).
