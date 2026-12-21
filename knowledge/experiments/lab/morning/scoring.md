Pre-reader: keys and tasks fixed before reader calls. Integer-only A–H
JSON object (optional outer JSON fence); invalid or repeated keys => zero.
Edda baseline uses 4 Go files split by blank lines, ranked with the entire
question, greedily including each whole block that still fits the UTF-8 byte
size of the draft. It is not a hand-selected optimal excerpt. The fourth arm
has all 4 files. Each arm also receives a common manual excerpt. Writers
had narrower source slices and no evaluation cases. Both drafts exceeded
the soft word limit; preserve unedited, use actual byte cap. H on replay
and C on needs intentionally test suspected draft errors. This is a stress
test designed after authorship, not a random sample of maintenance tasks.

After seeing test outcomes, add two **post-hoc**, manually selected code
excerpts targeted at missed evidence. `selected` in inputs.py selects these
by fixed line numbers under the same byte ceilings. The selector knows the
questions and earlier results, so is not an unsupervised control. Review
saw both drafts and all four full files but no test items, grades or answers.

Fresh A–H cases were constructed after review and deliberately target the
identified risks. Compare both raw drafts vs identical drafts plus the
independent erratum. No held-out case went to the authors or reviewer.
The same fresh exercise will also be used for three optional evidence desks:
full public code + manual, same plus two verified subject pages, and the
latter plus one simulated subscription pointer. No one actually subscribed.

Return policy: one slot among only the two new pages. Compare abstention,
first page by ID (alphabetical), first reverse link from the latest successful
.go read, Edda query alone and query fallback to that link only if no hit.
Both roles read the same code file; score four same-topic and four switch
questions once, not as 16 independent observations. Handwritten topic labels
and deliberately separate link targets; diagnostic, not generalization.
Pointer fixture: a lab-only subscription to board.go; real Edda routing and
Manager wake, no live subscription. Only ID and revision appended.

Drift test (offline): two labels × four lifecycle states on 2c9a60d and
9dbb6d9. Measure State.Inspect OwnScope; the old API takes nil instead of
empty Input. A deliberately selected source difference, including an
intermediate state a normal CLI reader may never see. Compare replaying old
observations as current vs keeping them with a provenance label but not
checking it vs refusing cross-version reuse and rechecking all eight. This
is not an Opus provenance sensitivity test.
