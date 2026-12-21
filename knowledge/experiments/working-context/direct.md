# Can the direct harness shorten and recover a conversation?

Two synthetic conversations via the local compatible gateway, requested
`gpt-6-luna`, in [the standalone example](../../../examples/harness/README.md).
Both used the original `-context-bytes 450` (intentionally small, now retired). The input included a
release color, a deprecated build reference and a series of obsolete timings.
The second turn supplied a release owner. No repository or shell was granted.

- **Directed edit.** Before the third turn, `/context` reported 645 bytes for
  two exchanges. The user asked for the first exchange to be folded, retaining
  the color and dropping the old timings and reference. The model used the tool
  and returned the correct color and owner. `/context` showed 364 bytes
  including the new exchange. The note kept cobalt but not the old reference.
  The next reply identified cobalt. After `/context restore`, a question
  without the identifier elicited the exact original `OBSOLETE-4182`.
- **No edit request.** After 642 bytes across two exchanges the model answered
  a color/owner question and drafted an announcement. It made no edit. The
  working view ended at 934 bytes across four exchanges. The announcement
  also claimed the build was ready without evidence, so correct recall should
  not be interpreted as general reliability.

The tasks were similar, not identical. These observations show that editing
and recovery work when exercised. They do not measure autonomous compaction
rates or cost savings. The transcript still occupied memory. The soft target
wasn't a provider limit, and shortening replay can invalidate a cached prefix.

The [offline tests](../../../internal/harness/context_test.go) check role and
budget boundaries, lossless restore, rollback after a failed turn, and that
crossing the target itself doesn't discard text. Run `go test -race
./internal/harness ./internal/provider ./internal/direct ./examples/harness` from the root.

## Follow-up: measuring provider input instead of replay bytes

The direct harness now reports the previous request's input tokens, without a
byte target or automatic intervention. Two fresh `gpt-6-luna` conversations
using the same `Reply only: ready.` prompt reported 54 input tokens each. The
gateway listing had no context capacity; the denominator was unknown by
default. Explicitly selecting the local Codex model catalog supplied an
estimate of 272,000 tokens, not the experimental maximum of 872,000. These
counts describe those requests only, not a guaranteed window or price.
See the [current controls](../../../examples/harness/README.md#working-context).
