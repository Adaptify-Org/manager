# What survived a smaller replay?

**An offline coverage check, not a model score.** At 512 estimated replay tokens,
retaining an exact original request plus an excerpt of a long diagnostic kept
all three conversation records in 8/8 cases and the labeled diagnostic summary
in 2/2. Recency alone kept all three in 0/8. This does **not** make 512 tokens
an appropriate context limit, or show that any agent followed these records.

## Method

Run `python3 -B knowledge/experiments/working-context/budget.py` with the two
local synthetic benchmark runs present (`benchmarks/results/context-claude-23177956`
and `context-claude-ad609ccf`, baseline `requests.jsonl` files; ignored local
artifacts). Four tasks repeated twice: `evolve`, `noise`, `recall`, `handoff`.
Stop at the first request containing the second user message, before observing
any subsequent actions. Never send or execute captured content.

- **Recent** keeps the new request and a contiguous suffix of visible messages,
  stopping before a tool batch that would not fit. It cannot reach records
  removed from the working view in `recall` and `handoff`.
- **Source** first reserves space for the whole original task message. Simulate
  one exact retrieval if absent. This assumes a known source ID, not successful
  search. Count the retrieved record, not the cost of discovering or fetching it.
- **Excerpt** also reserves the `summary:` line, when present, from tool outputs
  of at least 2,048 characters. This deliberately exploits a marker in these
  fixtures; unmarked diagnostics may not have such a useful excerpt. The
  excerpt is an observation, not an instruction or an executable tool record.

Budget uses approximately four characters per token in compact message JSON,
excluding constant system and tool definitions. Manager's UI estimates content
rather than JSON framing. These small fixtures do not warrant a 200k-token sweep.
The script measures a hypothetical packet, not a valid native provider request.

## Results

Cells are **original request + correction/follow-up + prior assistant reply**
(all three exact, out of 8) and **diagnostic summary** (out of 2 `noise` cases).

| Replay cap | Recent | Source | Excerpt |
| ---: | --- | --- | --- |
| 128 | 0/8, 0/2 | 0/8, 0/2 | 0/8, 0/2 |
| 256 | 0/8, 0/2 | 5/8, 0/2 | 5/8, 2/2 |
| 512 | 0/8, 0/2 | 8/8, 0/2 | 8/8, 2/2 |
| 1,024–4,096 | 2/8, 0/2 | 8/8, 0/2 | 8/8, 2/2 |
| 8,192 | 4/8, 2/2 | 8/8, 2/2 | 8/8, 2/2 |

**Decision:** measure composition before imposing limits. Do not silently restore
material the user asked to remove. A follow-up asking to recover an archived
fact is not blanket permission to replay everything. The next comparison needs
unseen tasks, actual authorized retrieval, correctness checks, repeated actions,
latency, total input including retrieval and cache effects, and user corrections.
