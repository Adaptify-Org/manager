# Local Bash preview experiment · 19 December 2026

Before measuring: same inputs, current Go preview vs two independent changes.
No replayed shell commands, model calls, remote tokenizer, or runtime installation.

1. No-effect clipping: a small omission near the 16 KiB boundary can cost more
   than returning the intact text. Compare current vs no trim when the preview
   plus a conservative 256-byte allowance for recovery metadata is at least
   as big as the original (never bypass binary or oversized fallback).
   Compare 16 KiB + {0,1,16,64,128,192,256,320,512,1024} on real Go JSON
   output prefixes and ordinary UTF-8. Also send eight tiny overruns followed
   by a truly long check. Count files, bytes, GLM standalone tokens and whether
   the ninth output remains recoverable. Keep stdio, exits and preview cap.
2. Split the 4 KiB diagnostic middle between first and last recognizable
   lines only when far apart. Keep edges and diagnostic vocabulary fixed.
   Compare the existing 12 stress fixtures; add long context on both sides
   of a first diagnostic, a later irrelevant line, three distinct errors,
   multibyte text, and a real Go failure surrounded by other packages. Score
   literal marker visibility and losses, not a model grade. A result that
   loses existing cases isn't a free improvement.
3. Check all 311 returned observations of the earlier diagnostics sample for
   parity; those are previews, not full process output. No private text saved.

A modest byte and disk win with no lost content near the cutoff is worth
considering. Hold broader selection changes if useful material disappears.

## Follow-up after the initial comparison

The 256-byte allowance sent more bytes at +192, +256 and +320, and
splitting lost two originally visible context markers. Keep both as
experimental arms only. Try a stricter rule: return original text only
when the excerpt itself is no smaller, before accounting for any recovery
notice. Preserve the rest byte-for-byte, including effective compression
on repetitive data and the invalid/binary and overflow paths. No claim
about frequency or general savings. Include the same near-boundary and
recovery checks, with the original 12 samples plus six stress samples.
