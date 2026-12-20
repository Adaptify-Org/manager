# Can an Environment Steward make evidence easier to encounter?

See also the [real-model cost comparison](cost-results/README.md): measured local inference for repairs and reading, including unsuccessful attempts.

**A retrieval pilot, not a demonstration of emergent collaboration.** The
Steward was a deterministic Manager Actor. Readers were scripted through the
installed harness's loopback interface, not reasoning models. The pilot measures
what reaches the reader, not what it believes, notices voluntarily or changes.
No external inference, live team, credentials or edits to the real harness.

## Paired observations

Two topics (retry after a write and restoring an edited conversation), three
fixed phrasings each and three unrelated probes. The same six relevant probes
and three controls ran in each condition. Each fresh copy had the same code,
role, tools, grants and first request hash. A scripted reader used one shell
call to read private interests and signals, then stopped. Previews were limited
to three hits, 360 characters per passage and **640 bytes total** including
source locations but excluding the constant heading. [Per-case results](results.json).

| Condition | Target note | All fact markers | Partial only | Test name | Both full markers and test name | Unrelated prompts with hits | Relevant bytes |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Changed-line Edda search | 6/6 | 0/6 | 2/6 | 5/6 | 0/6 | 2/3 | 2909 |
| Assistant rewrote two titles | 6/6 | 4/6 | 1/6 | 5/6 | 3/6 | 2/3 | 2982 |
| Rule-based Steward index | 6/6 | 5/6 | 1/6 | 6/6 | 5/6 | 2/3 | 3198 |

All 27 row scores repeated on the same Manager binary; not independent samples.
The title edit was informed by the questions. Its two note bodies were unchanged.
The index was a follow-up after the initial title pilot, not a blinded study.
The Steward received only changed documents (6,021 bytes), not reader queries,
scoring keys or chats. It produced two revision-pinned pointers (540 bytes),
taking 318 and 216 ms including local team setup, excluding compilation.
It selects a prose paragraph and the sole added test signature in the sole
explicitly linked changed test file. File links are navigation hints, not proof
of coverage. The host resolves the pointers against the original snapshot.
No edits to source material, no direct conversation with the readers.

The score is literal marker exposure in delivered passages, not semantics.
Retry markers: `503`, `11`, `two`, `one line`. Restore markers: `older-label`,
`restore`, `keep green`. A test name is not a test result. In `503 retry`, code
ranked first and left too little room for `one line`. Both insurance payment
and boarding pass prompts attracted unrelated hits in all conditions. The
index surfaced two off-topic sources on relevant prompts vs one for baseline.
No claim about improved developer decisions, cost effectiveness, autonomous
interest selection or other repositories follows from this sample.

## Reproduction

Manager on PATH, macOS, Go with cached dependencies, Python 3.9+, Node 22.18+,
trusted `../edda-public` (tested at `5603ee8`) or absolute `EDDA_DIR`.

```sh
python3 -B knowledge/experiments/attention-trial/steward.py
python3 -B knowledge/experiments/attention-trial/run.py
```

`prepare.py` exports pinned Manager revision `9dbb6d9`, adds a test for a 503
with `Retry-After: 11` in a temporary directory, and runs five trusted tests
with module downloads disabled. The fixture models arrival of the existing
restore test by omitting it in a synthetic earlier snapshot. The study copies
are selected source excerpts, not a buildable checkout. No reader patch is run.

`run.py` separately checks the baseline/trace × optional-interest/no-interest
mechanics, two counterbalanced slots plus two fresh returns. Controls select
an interest before the trace arrives or remain idle. Only added/replaced lines
are indexed (not deletions); no automatic wake, history replay or task. Its
optional `--port`, `--model`, `--out` mode is for an explicitly authorized,
trusted keyless offline local model only, not the Steward comparison. It is
not a network sandbox for the inference service. Maximum ten sessions and
five requests per session. Do not use a forwarding gateway.
