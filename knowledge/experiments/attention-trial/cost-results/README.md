# What did the Steward cost?

**Keep the rule-based index as a candidate, not an always-on model.** This
pilot showed a reading benefit, not a verified engineering improvement.

## Repairs: all twelve developer patches were empty

The installed Manager harness ran six developer sessions per condition, with
identical first-request hashes within each task, and a separate model Steward
session. Two small JSON regression expectations came from the pinned retry and
restore tests. The grader checks a single tracked file against an independent
answer key, not the model's reply or process status. No participant patch is
executed. In each condition the model Steward could produce a shared `guide.md`
for the two developers. Neither attempt produced one; the charge still counts.

| Condition | Baseline in / out | Index in / out | Model Steward arm in / out | Verified repairs per arm |
| --- | ---: | ---: | ---: | ---: |
| [Original](original.json) | 1793 / 85 | 1793 / 85 | 2664 / 107 | 0/2 |
| [Explicit tool request](explicit.json) | 7848 / 417 | 7822 / 355 | 8748 / 448 | 0/2 |

No original session called a tool. On a separate identical-request probe the
Steward asked for a specific task. The follow-up explicitly requested Bash in
all arms without changing Manager's base prompt. Each retry developer requested
four tools; restore developers requested none. Repeated identical commands:
2 baseline, 1 index, 2 model. This does **not** measure repeated investigations.
The model Steward cost 893 tokens in the original condition and 931 in the
follow-up. Cost per successful repair is undefined, not zero. These fixture
results cannot establish how stronger models would behave on repository work.

## Read-only follow-up: a different endpoint and task

[Recorded questions, delivered passages, answers and usage](reading.json).
Direct loopback inference, no harness tools. Six factual questions about two
fixtures and three unrelated controls per arm. The developer input differed
only in evidence, capped at 640 bytes. Edda's ordinary changed-line results
are the baseline. The deterministic Steward paired the observation paragraph
with a test signature. The model Steward instead selected a paragraph per
note before seeing the questions. It selected the link list both times.
This tests two specific strategies, not a general model vs rules ranking.

| Arm | Reader tokens | Steward tokens | Total in / out | Correct with evidence | Abstained on unrelated | Tokens per supported answer |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Baseline | 1819 | 0 | 1801 / 18 | 1/6 | 3/3 | 1819 |
| Rule-based index | 1854 | 0 | 1834 / 20 | 5/6 | 3/3 | 370.8 |
| Model selection | 1939 | 340 | 2257 / 22 | 0/6 | 3/3 | undefined |

The 35 extra tokens bought four additional exact answers in this sample.
The index itself took 460 ms including Actor setup, not compilation. Time in
reports covers session or inference calls plus the index when applicable,
not model loading, downloads, Edda query preparation, grading or setup. All
arms had zero reported cached input. The denominator counts exact answer
matches with an evidence marker, not lucky guesses or abstentions. Positive
answers were also read against their excerpts. One model, one run, fixed
interests and repeated topics; no independent sampling or human effort study.

## Accounting and reproduction

55 analytical calls: 36,560 input + 1,557 output = 38,117 tokens. Two separate
diagnostics (tool readiness and Steward replay) added 1,032 input and 54 output.
No external provider requests for inference. No token tariff, electricity,
hardware cost or time spent developing the experiment is included. Raw token
counts are not prices. If applicable, multiply input and output separately by
your rates and add local compute; do not infer savings from tokens alone.

Local Qwen3-1.7B Q8_0 (`Qwen/Qwen3-1.7B-GGUF` revision `90862c4b9d2787eaed51d12237eafdfe7c5f6077`,
SHA-256 `061b54daade076b5d3362dac252678d17da8c68f07560be70818cace6590cb1a`),
llama.cpp b13435 macOS arm64, one slot, context 12288, no prompt cache,
`--offline --no-webui --jinja --reasoning off --chat-template-kwargs '{"enable_thinking":false}' --alias qwen3`.
Requests: temperature 0, seed 19, max 512 output; at most five requests per
repair session. Different installed releases may change the harness prompt.
The reports include the frozen binary hash. No private chat or login was sent.

From `knowledge/experiments/attention-trial` with the [pilot prerequisites](../README.md):

```sh
python3 -B test_cost.py  # offline grader tests
# Only with your own trusted offline llama-server on 127.0.0.1, --api-key-file
# containing one fresh local key (not a provider credential). Use new output directories.
python3 -B cost.py --port "$PORT" --key-file "$KEY_FILE" --manager "$(command -v manager)" --out "$TMPDIR/original"
python3 -B cost.py --explicit --port "$PORT" --key-file "$KEY_FILE" --manager "$(command -v manager)" --out "$TMPDIR/explicit"
python3 -B read_cost.py --port "$PORT" --key-file "$KEY_FILE" --out "$TMPDIR/reading"
```
